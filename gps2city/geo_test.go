package gps2city

import (
	"strings"
	"testing"
)

func TestAddress(t *testing.T) {
	for _, tc := range []struct {
		lat, lon float64
		want     string
	}{
		{30.259, 120.139, "浙江省杭州市西湖区"}, {39.9163, 116.3972, "北京市东城区"}, {31.2397, 121.4998, "上海市浦东新区"},
	} {
		if got := Address(tc.lat, tc.lon); !strings.Contains(got, tc.want) {
			t.Errorf("got %q want %q", got, tc.want)
		}
	}
	if Address(1, 110) != "" || Address(51, -1) != "" {
		t.Fatal("unexpected match outside coverage")
	}
}
