package connectivity

import (
	"strings"
	"testing"
)

func TestReadOnlyCIFSMountInsideAProtectedService(t *testing.T) {
	const target = "/var/lib/mupibox-ng/mounts/nas/test"
	line := func(id, parent, device, source, addr, master string) string {
		return id + " " + parent + " " + device + " / " + target + " ro,nosuid shared:" + id + " " + master + " - cifs " + source + " ro,vers=3.1.1,addr=" + addr + ",soft"
	}
	lower := line("82", "580", "0:43", "//nas/music", "192.0.2.50", "master:34")
	upper := line("83", "489", "0:43", "//nas/music", "192.0.2.50", "master:34")
	for _, raw := range []string{lower + "\n" + upper, upper + "\n" + lower} {
		mount, ok := ReadOnlyCIFSMount(raw, target)
		if !ok || mount.ID != "83" || mount.Addr.String() != "192.0.2.50" {
			t.Fatalf("one share seen twice: %+v %v", mount, ok)
		}
	}
	// Numbers, not text: 100 is newer than 99.
	if mount, ok := ReadOnlyCIFSMount(line("100", "1", "0:43", "//nas/music", "192.0.2.50", "master:34")+"\n"+line("99", "2", "0:43", "//nas/music", "192.0.2.50", "master:34"), target); !ok || mount.ID != "100" {
		t.Fatalf("newest mount: %+v %v", mount, ok)
	}
	for name, second := range map[string]string{
		"stacked":       line("83", "82", "0:43", "//nas/music", "192.0.2.50", "master:34"),
		"other device":  line("83", "489", "0:44", "//nas/music", "192.0.2.50", "master:34"),
		"other share":   line("83", "489", "0:43", "//nas/other", "192.0.2.50", "master:34"),
		"other server":  line("83", "489", "0:43", "//nas/music", "192.0.2.51", "master:34"),
		"other master":  line("83", "489", "0:43", "//nas/music", "192.0.2.50", "master:35"),
		"not read-only": strings.Replace(upper, " ro,nosuid ", " rw,nosuid ", 1),
		"not SMB":       strings.Replace(upper, " - cifs ", " - ext4 ", 1),
	} {
		if mount, ok := ReadOnlyCIFSMount(lower+"\n"+second, target); ok {
			t.Errorf("%s: accepted %+v", name, mount)
		}
	}
	own := strings.ReplaceAll(lower, " master:34", "")
	if _, ok := ReadOnlyCIFSMount(own+"\n"+strings.Replace(own, "82 580", "83 489", 1), target); ok {
		t.Error("accepted two mounts that no host mount connects")
	}
}
