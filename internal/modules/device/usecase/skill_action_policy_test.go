package usecase

import (
	"testing"

	catalog "github.com/NSObjects/PersonaOS/internal/modules/catalog/domain"
)

func TestDemoActionPolicy(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want bool
	}{
		{"raise", testMotionCfg, true},
		{"lower", `{"tool":"self.otto.action","arguments":{"action":"hands_down","direction":-1,"speed":2000}}`, true},
		{"walk", `{"tool":"self.otto.action","arguments":{"action":"walk","direction":1,"speed":1000}}`, false},
		{"jump", `{"tool":"self.otto.action","arguments":{"action":"jump","direction":1,"speed":1000}}`, false},
		{"wave direction bug", `{"tool":"self.otto.action","arguments":{"action":"hand_wave","direction":1,"speed":1000}}`, false},
		{"arbitrary tool", `{"tool":"self.otto.set_trim","arguments":{"action":"hands_up","direction":1,"speed":1000}}`, false},
		{"implicit speed", `{"tool":"self.otto.action","arguments":{"action":"hands_up","direction":1}}`, false},
		{"fast", `{"tool":"self.otto.action","arguments":{"action":"hands_up","direction":1,"speed":100}}`, false},
		{"both hands", `{"tool":"self.otto.action","arguments":{"action":"hands_up","direction":0,"speed":1000}}`, false},
		{"extra", `{"tool":"self.otto.action","arguments":{"action":"hands_up","direction":1,"speed":1000,"steps":100}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := catalog.ParseDeviceActionConfig(tc.raw)
			if err != nil {
				t.Fatal(err)
			}
			if got := allowsDemoAction(cfg); got != tc.want {
				t.Fatalf("allowed=%t want=%t", got, tc.want)
			}
		})
	}
}
