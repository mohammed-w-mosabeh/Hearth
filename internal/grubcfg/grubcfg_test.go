package grubcfg

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const menu = `if [ "${next_entry}" ] ; then
   set default="${next_entry}"
   set next_entry=
fi
menuentry 'Debian GNU/Linux' --class debian $menuentry_id_option 'gnulinux-simple-aa' {
	search --no-floppy --fs-uuid --set=root aa
	linux	/boot/vmlinuz-6.12.9 root=UUID=aa ro quiet
	initrd	/boot/initrd.img-6.12.9
}
submenu 'Advanced options' $menuentry_id_option 'gnulinux-advanced-aa' {
	menuentry 'Debian, with Linux 6.12.9' $menuentry_id_option 'gnulinux-6.12.9-advanced-aa' {
		linux	/boot/vmlinuz-6.12.9 root=UUID=aa ro quiet
	}
	menuentry 'Debian, with Linux 6.12.9 (recovery mode)' $menuentry_id_option 'gnulinux-6.12.9-recovery-aa' {
		linux	/boot/vmlinuz-6.12.9 root=UUID=aa ro single
	}
	menuentry 'Debian, with Linux 6.12.6' $menuentry_id_option 'gnulinux-6.12.6-advanced-aa' {
		linux	/boot/vmlinuz-6.12.6 root=UUID=aa ro quiet
	}
}
`

func TestMenu(t *testing.T) {
	if n := len(Entries(menu)); n != 4 {
		t.Fatalf("%d entries", n)
	}
	if d := Default(menu); d == nil || d.Kernel != "6.12.9" || !d.Top {
		t.Fatalf("default %+v", d)
	}
	for r, want := range map[string]string{"6.12.9": "gnulinux-advanced-aa>gnulinux-6.12.9-advanced-aa", "6.12.6": "gnulinux-advanced-aa>gnulinux-6.12.6-advanced-aa", "6.1": ""} {
		if got := ForKernel(menu, r); got != want {
			t.Errorf("%s: %q", r, got)
		}
	}
}

func TestChooseOnce(t *testing.T) {
	name := filepath.Join(t.TempDir(), "grubenv")
	if err := os.WriteFile(name, []byte(envHead+"saved_entry=x\nnext_entry=old\n"+strings.Repeat("#", envSize-len(envHead)-29)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ChooseOnce(name, "a>b"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(name) // #nosec G304 -- a file this test made
	if len(b) != envSize || !strings.HasPrefix(string(b), envHead+"saved_entry=x\nnext_entry=a>b\n##") {
		t.Fatalf("%d %.80q", len(b), b)
	}
	if ChooseOnce(name, "a\nb=c") == nil {
		t.Error("a line break was taken")
	}
	_ = os.WriteFile(name, []byte("something"), 0o600)
	if ChooseOnce(name, "a") == nil {
		t.Error("a file that is no block was written")
	}
}
