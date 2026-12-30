package broker

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/user"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
	"github.com/mohammed-w-mosabeh/hearth/internal/sambaroot"
)

const (
	// ActionSambaJoin and ActionSambaPassword are the two explicit steps
	// before a user can share folders (SECURITY S35). Neither is kept.
	ActionSambaJoin     = "org.hearth.samba.join"
	ActionSambaPassword = "org.hearth.samba.password" // #nosec G101 -- a polkit action name
	// SambaGroup is Debian's group of those who may make user shares.
	SambaGroup = "sambashare"
	// sambaJoinUnit is started with the caller's name.
	sambaJoinUnit = "hearth-sambashare@"
)

// SambaPasswordParams are samba.set_password's params: the password alone.
type SambaPasswordParams struct {
	Password string `json:"password"`
}

// SambaStatus is samba.status's answer.
type SambaStatus struct {
	*sambaroot.Status
	User   string `json:"user"`   // the caller
	Member bool   `json:"member"` // of sambashare, by the system's list
	// Active: the calling session has the group too. A session keeps the
	// groups it had when it began.
	Active bool `json:"active"`
}

// SambaConfig configures SambaMethods. Empty fields are the real ones.
type SambaConfig struct {
	Bus       func(ctx context.Context) (SystemBus, error)
	Poll      time.Duration
	Installed func() bool
	Ask       func(ctx context.Context, q sambaroot.Request) (sambaroot.Reply, error)
	Name      func(uid uint32) (string, error)
	Member    func(name string) (has, exists bool)
	Active    func(pid int32) bool
	Join      func(ctx context.Context, name string) error
}

// SambaMethods are the three methods of the shares. Making and removing a
// share needs no root: Samba lets members of sambashare do it.
func SambaMethods(c SambaConfig) []Method {
	if c.Installed == nil {
		c.Installed = sambaroot.Installed
	}
	if c.Ask == nil {
		c.Ask = func(ctx context.Context, q sambaroot.Request) (sambaroot.Reply, error) {
			return sambaroot.Ask(ctx, "", q)
		}
	}
	if c.Name == nil {
		c.Name = accountName
	}
	if c.Member == nil {
		c.Member = inGroup
	}
	if c.Active == nil {
		c.Active = processInGroup
	}
	if c.Poll == 0 {
		c.Poll = 200 * time.Millisecond
	}
	if c.Join == nil {
		c.Join = func(ctx context.Context, name string) error {
			return RunOneshot(ctx, c.Bus, c.Poll, "usermod", sambaJoinUnit+name+".service")
		}
	}
	installed := func() error {
		if !c.Installed() {
			return Errorf(CodeNotFound, "samba is not installed")
		}
		return nil
	}
	password := func(p json.RawMessage) (string, error) {
		var q SambaPasswordParams
		d := json.NewDecoder(bytes.NewReader(p))
		d.DisallowUnknownFields()
		if d.Decode(&q) != nil {
			return "", Errorf(CodeBadParams, "samba.set_password takes a password")
		}
		if safeexec.SambaPassword(q.Password) != nil {
			return "", Errorf(CodeBadParams, "a password has 8 to 127 characters on one line")
		}
		return q.Password, nil
	}
	return []Method{{
		Name: "samba.status", Timeout: time.Minute,
		Handle: func(ctx context.Context, who Caller, p json.RawMessage) (any, error) {
			if err := noParams(p); err != nil {
				return nil, err
			}
			if err := installed(); err != nil {
				return nil, err
			}
			r, err := c.Ask(ctx, sambaroot.Request{Op: sambaroot.OpStatus})
			if err != nil || r.Status == nil {
				return nil, Errorf(CodeFailed, "samba's state could not be read")
			}
			out := SambaStatus{Status: r.Status}
			if name, err := c.Name(who.UID); err == nil {
				out.User = name
				out.Member, _ = c.Member(name)
				out.Active = c.Active(who.PID)
			}
			return out, nil
		},
	}, {
		Name: "samba.enable_user", Privileged: true, ConflictFirst: true, Action: ActionSambaJoin, Timeout: time.Minute,
		Check: func(_ context.Context, p json.RawMessage) error {
			if err := noParams(p); err != nil {
				return err
			}
			if err := installed(); err != nil {
				return err
			}
			if _, exists := c.Member(""); !exists {
				return Errorf(CodeNotFound, "the group sambashare does not exist")
			}
			return nil
		},
		Handle: func(ctx context.Context, who Caller, _ json.RawMessage) (any, error) {
			name, err := c.Name(who.UID)
			if err != nil {
				return nil, err
			}
			if has, _ := c.Member(name); has {
				return map[string]bool{"done": true}, nil
			}
			if err := c.Join(ctx, name); err != nil {
				return nil, Errorf(CodeFailed, "the account could not be added to sambashare")
			}
			return map[string]bool{"done": true}, nil
		},
	}, {
		Name: "samba.set_password", Privileged: true, ConflictFirst: true, Action: ActionSambaPassword, Timeout: time.Minute,
		Check: func(_ context.Context, p json.RawMessage) error {
			if _, err := password(p); err != nil {
				return err
			}
			return installed()
		},
		// Not even its hash is kept: a short password could be found from it.
		Redact: func(json.RawMessage) json.RawMessage { return json.RawMessage(`{"password":"masked"}`) },
		Handle: func(ctx context.Context, who Caller, p json.RawMessage) (any, error) {
			pw, err := password(p)
			if err != nil {
				return nil, err
			}
			name, err := c.Name(who.UID)
			if err != nil {
				return nil, err
			}
			r, err := c.Ask(ctx, sambaroot.Request{Op: sambaroot.OpPassword, User: name, Password: pw})
			if err != nil || r.Error != "" {
				return nil, Errorf(CodeFailed, "samba did not take the password")
			}
			return map[string]bool{"done": true}, nil
		},
	}}
}

// accountName is the caller's account: a person's, with a plain name.
func accountName(uid uint32) (string, error) {
	u, err := user.LookupId(strconv.FormatUint(uint64(uid), 10))
	if err != nil || uid < 1000 || uid >= 65534 || safeexec.UnixName(u.Username) != nil {
		return "", Errorf(CodeRefused, "only a person's account can share folders")
	}
	return u.Username, nil
}

// inGroup asks the system's list, not the caller's running session.
func inGroup(name string) (has, exists bool) {
	g, err := user.LookupGroup(SambaGroup)
	if err != nil {
		return false, false
	}
	if name == "" {
		return false, true
	}
	u, err := user.Lookup(name)
	if err != nil {
		return false, true
	}
	ids, err := u.GroupIds()
	return err == nil && slices.Contains(ids, g.Gid), true
}

// processInGroup looks at a process itself. It is for the page only: what a
// user may do is decided by Samba's folder.
func processInGroup(pid int32) bool {
	g, err := user.LookupGroup(SambaGroup)
	if err != nil {
		return false
	}
	b, err := os.ReadFile("/proc/" + strconv.Itoa(int(pid)) + "/status")
	if err != nil {
		return false
	}
	for l := range strings.Lines(string(b)) {
		if rest, ok := strings.CutPrefix(l, "Groups:"); ok {
			return slices.Contains(strings.Fields(rest), g.Gid)
		}
	}
	return false
}
