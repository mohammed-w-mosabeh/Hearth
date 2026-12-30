package restic

import (
	"fmt"
	"net/url"
	"path"
	"strings"
	"time"
)

// Kit is all that is needed to get the files back on another machine without
// Hearth. It is shown to the user and never written anywhere by Hearth.
type Kit struct {
	Name     string `json:"name"` // of the file
	Where    string `json:"where"`
	Password string `json:"password"`
	// Commands to type, one per line.
	Commands []string `json:"commands"`
	// Also says that the target asks for keys or a login that are not here.
	Also string `json:"also"` // s3, b2, rest, sftp, rclone or ""
	Text string `json:"text"` // the file
}

// quote makes one word of a shell command.
func quote(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./:@") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// KitFor is what a kit is made from.
type KitFor struct {
	File     string // the kit's name
	Name     string // of the backup
	Target   Target
	Host     string
	Password string
	Now      time.Time
	// Holds are the lines that say who can read what with it, After what to do
	// with the restored files. Root's own backup is restored by root.
	Holds, After []string
	Root         bool
}

// Kit makes the recovery kit.
func (p KitFor) Kit() (*Kit, error) {
	host, password := p.Host, p.Password
	at := "/media/disk"
	repo, err := p.Target.Repository(at)
	if err != nil {
		return nil, err
	}
	k := &Kit{Name: p.File, Where: repo, Password: password}
	cmds := []string{"sudo apt install restic"}
	switch t := p.Target; t.Kind {
	case Disk:
		k.Where = fmt.Sprintf("the folder %s on the disk with the UUID %s", t.Path, t.UUID)
		cmds = append(cmds, "sudo mkdir -p "+at, "sudo mount UUID="+t.UUID+" "+at)
	case S3:
		k.Also = t.Kind
		cmds = append(cmds, "read -r AWS_ACCESS_KEY_ID; export AWS_ACCESS_KEY_ID", "read -rs AWS_SECRET_ACCESS_KEY; export AWS_SECRET_ACCESS_KEY")
		if t.Region != "" {
			cmds = append(cmds, "export AWS_DEFAULT_REGION="+quote(t.Region))
		}
	case B2:
		k.Also = t.Kind
		cmds = append(cmds, "read -r B2_ACCOUNT_ID; export B2_ACCOUNT_ID", "read -rs B2_ACCOUNT_KEY; export B2_ACCOUNT_KEY")
	case Rest:
		k.Also = t.Kind
		cmds = append(cmds, "read -r RESTIC_REST_USERNAME; export RESTIC_REST_USERNAME", "read -rs RESTIC_REST_PASSWORD; export RESTIC_REST_PASSWORD")
	case SFTP:
		k.Also = t.Kind
		cmds = append(cmds, "ssh "+sshPort(t.Port)+quote(t.User+"@"+t.Host)+" true")
	case Rclone:
		k.Also = t.Kind
		cmds = append(cmds, "sudo apt install rclone", "rclone config")
	}
	run := "restic "
	switch {
	case p.Target.Kind == Disk:
		run = "sudo restic " // the disk was mounted by root
	case p.Root:
		run = "sudo -E restic " // with the keys that were read
	}
	run += "-r " + quote(repo) + " "
	k.Commands = append(cmds, run+"snapshots", run+"restore latest --host "+quote(host)+" --target "+quote("/home/restored"))
	if p.Target.Kind != Disk && !p.Root {
		k.Commands[len(k.Commands)-1] = run + "restore latest --host " + quote(host) + ` --target "$HOME/restored"`
	}

	var b strings.Builder
	line := func(s string, a ...any) { fmt.Fprintf(&b, s+"\n", a...) }
	line("RECOVERY KIT for the backup \"%s\"", p.Name)
	line("Written by Hearth on %s", p.Now.Format("2006-01-02"))
	line("")
	for _, l := range p.Holds {
		line("%s", l)
	}
	line("")
	line("Where the backup is:  %s", k.Where)
	line("Password:             %s", password)
	line("Runs are marked:      %s", host)
	line("")
	line("To get it all back on any Debian or Ubuntu machine, without Hearth,")
	line("open a terminal and type these lines one after another. restic asks for the")
	line("password above.")
	line("")
	for _, c := range k.Commands {
		line("    %s", c)
	}
	line("")
	for _, h := range hints[k.Also] {
		line("%s", h)
	}
	for _, l := range p.After {
		line("%s", l)
	}
	line("\"latest\" can be replaced by the ID of an older run from the list that")
	line("\"snapshots\" prints.")
	k.Text = b.String()
	return k, nil
}

func sshPort(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("-p %d ", n)
}

var hints = map[string][]string{
	S3:     {"The two \"read\" lines wait for the access key and the secret key of your", "storage. They are not on this page: your provider's site shows or renews them.", ""},
	B2:     {"The two \"read\" lines wait for the key ID and the application key. They are", "not on this page: the site of Backblaze makes new ones.", ""},
	Rest:   {"The two \"read\" lines wait for the name and the password of the REST server.", "Leave them empty if it asks for none. They are not on this page.", ""},
	SFTP:   {"The \"ssh\" line checks that the server lets you in. If it does not, the new", "machine's key has to be added there first.", ""},
	Rclone: {"\"rclone config\" signs in to your cloud again. Give the remote the name that", "stands after \"rclone:\" above.", ""},
}

// Describe is a target in one line, without secrets, for lists and the audit.
func (t Target) Describe() string {
	switch t.Kind {
	case Folder:
		return t.Path
	case Disk:
		return t.UUID + ":" + t.Path
	case SFTP:
		return t.User + "@" + t.Host + ":" + t.Path
	case S3:
		u, _ := url.Parse(t.URL)
		if u == nil {
			return t.Bucket
		}
		return path.Join(u.Host, t.Bucket, t.Path)
	case B2:
		return path.Join("b2", t.Bucket, t.Path)
	case Rest:
		return t.URL
	}
	return t.Remote + ":" + t.Path
}
