package hardware

import (
	"os"
	"strings"
	"testing"
)

func TestProfiles(t *testing.T) {
	if Router("unknown").Model != "unknown" || Router("gl-be14000") == Router("unknown") {
		t.Fatal("router fallback")
	}
	if _, ok := Lookup("0000:0000"); ok {
		t.Fatal("unknown capture accepted")
	}
	for _, d := range drivers {
		if got, ok := Lookup(d.ID()); !ok || got != d {
			t.Fatal(d)
		}
		if _, err := os.Stat("../capture/" + strings.TrimSuffix(d.Helper, "-capture") + "/main.c"); err != nil {
			t.Fatal(err)
		}
	}
}
