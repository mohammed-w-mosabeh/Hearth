// Package unitctl implements the service actions (SPEC 10, ROADMAP 1.13,
// 5.1): start, stop, restart, enable, disable, mask and unmask systemd
// units, system or user, through the managers' D-Bus APIs, and resource
// limits through a drop-in (package dropin; system units through the broker). hearthd never runs as root: for system
// units systemd asks polkit, which shows the desktop's authentication
// dialog (the calls allow interactive authorization).
//
// Stopping, restarting or disabling a critical unit (services.Critical) is
// raised to destructive: it needs a preview and the unit's name typed back
// (SECURITY S16). hearthd's own unit is never stopped or disabled from
// its UI.
package unitctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
	"github.com/mohammed-w-mosabeh/hearth/internal/dropin"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
	"github.com/mohammed-w-mosabeh/hearth/internal/services"
)

const (
	systemd = "org.freedesktop.systemd1"
	manager = "org.freedesktop.systemd1.Manager"
	objPath = dbus.ObjectPath("/org/freedesktop/systemd1")
)

// Reasons an item is blocked or failed; the UI translates them.
const (
	ReasonSelf         = "self"         // hearthd's own unit
	ReasonUnauthorized = "unauthorized" // polkit refused or the dialog was cancelled
	ReasonNotFound     = "not-found"    // no such unit
	ReasonMasked       = "masked"       // masked units cannot start
	ReasonNoInstall    = "no-install"   // no [Install] section: cannot be enabled
	ReasonJobFailed    = "job-failed"   // the job ended badly (Detail: systemd's result)
	ReasonError        = "error"        // anything else (Detail: the error)
)

// Bus is a manager connection (dbusx.Conn in production).
type Bus interface {
	dbusx.Bus
	CallInteractive(ctx context.Context, dest string, path dbus.ObjectPath, method string, out []any, args ...any) error
	Close() error
}

// userBus is the user's own manager: it never asks polkit, so its calls
// need no interactive authorization, and run as well when nobody is at
// the screen (an automation, SECURITY S15d).
type userBus struct{ Bus }

func (b userBus) CallInteractive(ctx context.Context, dest string, path dbus.ObjectPath, method string, out []any, args ...any) error {
	return b.Call(ctx, dest, path, method, out, args...)
}

// Broker calls hearth-broker (*broker.Client in production).
type Broker interface {
	Call(ctx context.Context, method string, params, out any) error
}

// Config configures the unit actions.
type Config struct {
	System, User func(ctx context.Context) (Bus, error)
	// Self is hearthd's own unit as a target ("user/hearthd.service").
	Self string
	// JobWait bounds how long a start/stop/restart is followed; a job
	// still running then is reported as done (the list shows the rest).
	JobWait time.Duration
	// UserDir (~/.config/systemd/user) and SystemDir are where drop-ins
	// live; hearthd only reads SystemDir, the broker writes it.
	UserDir, SystemDir string
	Broker             Broker
}

type ctl struct{ cfg Config }

// Target parses "<scope>/<unit>".
func Target(s string) (scope, name string, err error) {
	scope, name, ok := strings.Cut(s, "/")
	if !ok || (scope != services.ScopeSystem && scope != services.ScopeUser) {
		return "", "", errors.New(`target must be "system/<unit>" or "user/<unit>"`)
	}
	if err := safeexec.UnitName(name); err != nil {
		return "", "", err
	}
	if strings.Contains(name, "@.") {
		return "", "", errors.New("a template unit cannot be acted on; pick an instance")
	}
	return scope, name, nil
}

type op struct {
	name     string
	risk     actions.Risk
	escalate bool // critical units need the typed confirmation
	self     bool // refused on hearthd's own unit
	own      bool // refused on every hearth* unit
	params   bool // takes directives (the rest take none)
}

var ops = []op{
	{name: "start", risk: actions.Safe},
	{name: "stop", risk: actions.Reversible, escalate: true, self: true},
	{name: "restart", risk: actions.Reversible, escalate: true, self: true},
	// reload makes it read its settings again; one that cannot is restarted
	// if it runs, and one that does not run is left alone.
	{name: "reload", risk: actions.Reversible, escalate: true, self: true},
	{name: "enable", risk: actions.Reversible},
	{name: "disable", risk: actions.Reversible, escalate: true, self: true},
	{name: "mask", risk: actions.Reversible, escalate: true, own: true},
	{name: "unmask", risk: actions.Reversible},
	{name: "override", risk: actions.Reversible, escalate: true, own: true, params: true},
}

// Register adds the unit/* actions to reg.
func Register(reg *actions.Registry, cfg Config) {
	if cfg.Self == "" {
		cfg.Self = "user/hearthd.service"
	}
	if cfg.JobWait == 0 {
		cfg.JobWait = 30 * time.Second
	}
	c := &ctl{cfg: cfg}
	reg.Register(c.capAction())
	for _, o := range ops {
		reg.Register(actions.Action{Kind: "unit", Name: o.name, Risk: o.risk,
			Validate: func(r actions.Request) error {
				if !o.params && len(r.Params) != 0 {
					return errors.New("params must be empty")
				}
				_, name, err := Target(r.Target)
				if err != nil || !o.params {
					return err
				}
				if strings.HasPrefix(name, "hearth") {
					return nil // the plan says why
				}
				if err := dropin.ValidUnit(name); err != nil {
					return err
				}
				return dropin.Validate(r.Params)
			},
			Plan: func(_ context.Context, r actions.Request) (actions.Plan, error) { return c.plan(o, r) },
			Run: func(ctx context.Context, r actions.Request, p actions.Plan) (actions.Result, error) {
				return c.run(ctx, o, r, p)
			}})
	}
}

func (c *ctl) plan(o op, r actions.Request) (actions.Plan, error) {
	target := r.Target
	scope, name, err := Target(target)
	if err != nil {
		return actions.Plan{}, actions.Errorf(http.StatusBadRequest, "%v", err)
	}
	it := actions.Item{ID: target, Name: name, Detail: scope}
	p := actions.Plan{Summary: o.name + " " + name, Items: []actions.Item{}, Blocked: []actions.Blocked{}}
	if (o.self && target == c.cfg.Self) || (o.own && strings.HasPrefix(name, "hearth")) {
		p.Blocked = append(p.Blocked, actions.Blocked{Item: it, Reason: ReasonSelf})
		return p, nil
	}
	if o.params {
		p.Items = append(p.Items, actions.Item{ID: target, Name: name, Detail: string(dropin.Render(r.Params))})
	} else {
		p.Items = append(p.Items, it)
	}
	if o.escalate && services.Critical(scope, name) {
		p.Risk, p.Confirm = actions.Destructive, name
	}
	return p, nil
}

func (c *ctl) run(ctx context.Context, o op, r actions.Request, p actions.Plan) (actions.Result, error) {
	res := actions.Result{Failed: []actions.Blocked{}}
	if len(p.Items) == 0 {
		return res, nil
	}
	scope, name, err := Target(r.Target)
	if err != nil {
		return res, err
	}
	if o.name == "override" && scope == services.ScopeSystem {
		if err := c.cfg.Broker.Call(ctx, "unit.override", dropin.Params{Unit: name, Directives: r.Params}, nil); err != nil {
			res.Failed = append(res.Failed, failure(p.Items[0], err))
			return res, nil
		}
		res.Done = 1
		return res, nil
	}
	dial := c.cfg.System
	if scope == services.ScopeUser {
		dial = func(ctx context.Context) (Bus, error) {
			b, err := c.cfg.User(ctx)
			if err != nil {
				return nil, err
			}
			return userBus{b}, nil
		}
	}
	bus, err := dial(ctx)
	if err != nil {
		return res, actions.Errorf(http.StatusServiceUnavailable, "cannot reach the %s manager: %v", scope, err)
	}
	defer func() { _ = bus.Close() }()

	switch o.name {
	case "start", "stop", "restart":
		err = c.job(ctx, bus, strings.ToUpper(o.name[:1])+o.name[1:]+"Unit", name)
	case "reload":
		if stale(ctx, bus, name) {
			err = c.reload(ctx, bus)
		}
		if err == nil {
			err = c.job(ctx, bus, "ReloadOrTryRestartUnit", name)
		}
	case "enable":
		var carries bool
		var changes []change
		if err = bus.CallInteractive(ctx, systemd, objPath, manager+".EnableUnitFiles", []any{&carries, &changes},
			[]string{name}, false, false); err == nil {
			if !carries && len(changes) == 0 {
				err = errNoInstall
			} else {
				err = c.reload(ctx, bus)
			}
		}
	case "disable":
		var changes []change
		if err = bus.CallInteractive(ctx, systemd, objPath, manager+".DisableUnitFiles", []any{&changes},
			[]string{name}, false); err == nil {
			err = c.reload(ctx, bus)
		}
	case "mask":
		var changes []change
		if err = bus.CallInteractive(ctx, systemd, objPath, manager+".MaskUnitFiles", []any{&changes},
			[]string{name}, false, false); err == nil {
			err = c.reload(ctx, bus)
		}
	case "unmask":
		var changes []change
		if err = bus.CallInteractive(ctx, systemd, objPath, manager+".UnmaskUnitFiles", []any{&changes},
			[]string{name}, false); err == nil {
			err = c.reload(ctx, bus)
		}
	case "override":
		if err = dropin.Write(c.cfg.UserDir, name, r.Params); err == nil {
			err = c.reload(ctx, bus)
		}
	}
	if err != nil {
		res.Failed = append(res.Failed, failure(p.Items[0], err))
		return res, nil
	}
	res.Done = 1
	return res, nil
}

// change is one entry of EnableUnitFiles/DisableUnitFiles' a(sss).
type change struct {
	Type, Filename, Destination string
}

var errNoInstall = errors.New("no [Install] section")

// jobError is a job that ended with a result other than "done".
type jobError struct{ result string }

func (e *jobError) Error() string { return "job " + e.result }

// job runs method (StartUnit, StopUnit, RestartUnit) and follows the job
// to its end.
func (c *ctl) job(ctx context.Context, bus Bus, method, name string) error {
	wctx, cancel := context.WithTimeout(ctx, dbusx.InteractiveTimeout+c.cfg.JobWait)
	defer cancel()
	sigs, err := bus.Watch(wctx, dbus.WithMatchObjectPath(objPath), dbus.WithMatchInterface(manager), dbus.WithMatchMember("JobRemoved"))
	if err != nil {
		return err
	}
	if err := bus.Call(wctx, systemd, objPath, manager+".Subscribe", nil); err != nil {
		return err
	}
	var job dbus.ObjectPath
	if err := bus.CallInteractive(wctx, systemd, objPath, manager+"."+method, []any{&job}, name, "replace"); err != nil {
		return err
	}
	// Authorization is over once the call returns: from here only the
	// job itself is waited for.
	timeout := time.After(c.cfg.JobWait)
	for {
		select {
		case <-timeout:
			return nil // still running; the Services list follows it
		case <-wctx.Done():
			return nil
		case s, ok := <-sigs:
			if !ok {
				return errors.New("lost the connection to systemd")
			}
			if len(s.Body) != 4 {
				continue
			}
			if p, _ := s.Body[1].(dbus.ObjectPath); p != job {
				continue
			}
			if r, _ := s.Body[3].(string); r != "done" {
				return &jobError{result: r}
			}
			return nil
		}
	}
}

// reload is systemctl daemon-reload, as systemctl enable/disable do.
func (c *ctl) reload(ctx context.Context, bus Bus) error {
	return bus.CallInteractive(ctx, systemd, objPath, manager+".Reload", nil)
}

// stale reports whether the unit's own files changed since systemd read them.
func stale(ctx context.Context, bus Bus, name string) bool {
	var path dbus.ObjectPath
	if bus.Call(ctx, systemd, objPath, manager+".LoadUnit", []any{&path}, name) != nil {
		return false
	}
	props, err := bus.GetAll(ctx, systemd, path, "org.freedesktop.systemd1.Unit")
	if err != nil {
		return false
	}
	need, _ := props["NeedDaemonReload"].Value().(bool)
	return need
}

// failure turns an error into a failed item with a reason.
func failure(it actions.Item, err error) actions.Blocked {
	var je *jobError
	switch {
	case errors.As(err, &je):
		it.Detail = je.result
		return actions.Blocked{Item: it, Reason: ReasonJobFailed}
	case errors.Is(err, errNoInstall):
		return actions.Blocked{Item: it, Reason: ReasonNoInstall}
	case errors.Is(err, broker.ErrUnauthorized):
		return actions.Blocked{Item: it, Reason: ReasonUnauthorized}
	}
	switch dbusx.ErrorName(err) {
	case "org.freedesktop.DBus.Error.AccessDenied", "org.freedesktop.DBus.Error.InteractiveAuthorizationRequired",
		"org.freedesktop.PolicyKit1.Error.NotAuthorized", "org.freedesktop.PolicyKit1.Error.Cancelled":
		return actions.Blocked{Item: it, Reason: ReasonUnauthorized}
	case "org.freedesktop.systemd1.NoSuchUnit", "org.freedesktop.systemd1.LoadFailed", "org.freedesktop.DBus.Error.FileNotFound":
		return actions.Blocked{Item: it, Reason: ReasonNotFound}
	case "org.freedesktop.systemd1.UnitMasked":
		return actions.Blocked{Item: it, Reason: ReasonMasked}
	}
	it.Detail = fmt.Sprint(errors.Unwrap(err))
	if it.Detail == "<nil>" {
		it.Detail = err.Error()
	}
	return actions.Blocked{Item: it, Reason: ReasonError}
}

// Override is the unit's current hearth.conf.
type Override struct {
	Directives dropin.Directives `json:"directives"`
}

// HandleOverride answers GET /api/v1/services/{scope}/{name}/override.
func HandleOverride(cfg Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope, name, err := Target(r.PathValue("scope") + "/" + r.PathValue("name"))
		if err == nil {
			err = dropin.ValidUnit(name)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		dir := cfg.SystemDir
		if scope == services.ScopeUser {
			dir = cfg.UserDir
		}
		d, err := dropin.Read(dir, name)
		if err != nil && !errors.Is(err, os.ErrPermission) {
			http.Error(w, "cannot read the override", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(Override{Directives: d})
	}
}
