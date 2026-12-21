package filters

import (
	"strings"
	"time"

	"github.com/longbai/cloudphotos/huaweiphotos/internal/apperr"
	"github.com/longbai/cloudphotos/huaweiphotos/internal/model"
)

// Date-only bounds are handled by Apply. Timestamps with an explicit zone
// compare instants, and floating timestamps compare local capture time.
func timeBounds(o *Options) ([]pred, error) {
	var out []pred
	for _, x := range []struct {
		name  string
		v     string
		lower bool
	}{{"from-time", o.FromTime, true}, {"to-time", o.ToTime, false}} {
		if x.v == "" {
			continue
		}
		v := x.v
		if len(v) == 5 {
			v += ":00"
		}
		if _, err := time.Parse("15:04:05", v); err != nil || len(v) != 8 {
			return nil, apperr.Usagef("--%s expects HH:MM or HH:MM:SS", x.name)
		}
		out = append(out, func(a *model.Asset) bool { return len(a.TakenLocal) >= 19 && (a.TakenLocal[11:19] >= v) == x.lower })
	}
	for _, x := range []struct {
		name  string
		v     *string
		lower bool
	}{{"from-date", &o.FromDate, true}, {"to-date", &o.ToDate, false}} {
		if !strings.Contains(*x.v, "T") {
			continue
		}
		if x.lower && o.From != "" || !x.lower && o.Before != "" {
			return nil, apperr.Usagef("conflicting timestamp and date bounds")
		}
		bound, err := time.Parse(time.RFC3339, *x.v)
		zoned := err == nil
		const local = "2006-01-02T15:04:05"
		if !zoned {
			bound, err = time.Parse(local, *x.v)
		}
		if err != nil {
			return nil, apperr.Usagef("invalid --%s timestamp", x.name)
		}
		*x.v = ""
		out = append(out, func(a *model.Asset) bool {
			layout, v := local, a.TakenLocal
			if zoned {
				layout, v = time.RFC3339, v+a.TakenOffset
			}
			t, err := time.Parse(layout, v)
			return err == nil && t.Before(bound) != x.lower
		})
	}
	return out, nil
}
