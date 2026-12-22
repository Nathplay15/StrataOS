package api

import (
	"testing"

	"strataos/internal/energy"
	"strataos/internal/i18n"
)

// The energy report notification is translated as a whole text.
func TestEnergyReportTextTranslated(t *testing.T) {
	r := energy.Report{Month: "2026-11", KWh: 21.6, AvgWatts: 30, Cost: 5.4, Source: "measured"}
	for _, price := range []bool{true, false} {
		for _, src := range []string{"measured", "typical", "estimated"} {
			r.Source = src
			en := energyReportText(r, "€", price)
			if fr := i18n.T("fr", en); fr == en {
				t.Fatalf("not translated: %q", en)
			}
		}
	}
	if got := i18n.Lines("fr", "\n⚡ Energy\n• "+energyReportText(r, "€", true)+"\n"); got == "" || got == "\n⚡ Energy\n" {
		t.Fatalf("lines: %q", got)
	}
	if got := i18n.T("fr", energyReportText(energy.Report{Month: "2026-11", KWh: 21.6, AvgWatts: 30, Cost: 5.4, Source: "measured"}, "€", true)); got != "Énergie consommée en 2026-11 : 21.6 kWh, environ 5.40 € (mesurée, moyenne 30 W)" {
		t.Fatalf("fr: %q", got)
	}
}
