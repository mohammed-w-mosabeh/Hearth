package modes

import "testing"

func TestHissaProfileInAFile(t *testing.T) {
	for v, ok := range map[string]bool{"Very strict": true, "قوي": true, " own": false, "a ": false, `a\nb`: false} {
		m, err := Parse("m", []byte("name = \"M\"\n[session]\nhissa_profile = \""+v+"\"\n"))
		if (err == nil) != ok {
			t.Errorf("%q: %v", v, err)
		}
		if ok && (len(m.ActionItems()) != 1 || m.ActionItems()[0] != Item{Kind: KindSetting, Target: SettingHissa, Do: v}) {
			t.Errorf("%q: %+v", v, m.ActionItems())
		}
	}
}
