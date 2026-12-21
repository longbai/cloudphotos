// Package gps2city resolves WGS84 locations and place names offline using a shared SQLite gazetteer.
package gps2city

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"math"
	"strconv"
	"strings"
	"sync"
)

//go:embed districts.gz
var data []byte

type point struct{ x, y int64 }
type ring struct {
	name     string
	min, max point
	points   []point
}

var index = sync.OnceValue(func() map[point][]*ring {
	rd, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		panic(err)
	}
	defer rd.Close()
	s := bufio.NewScanner(rd)
	s.Buffer(nil, 16<<20)
	grid := map[point][]*ring{}
	for s.Scan() {
		fields := strings.Fields(s.Text())
		r := &ring{name: fields[0], min: point{1800000, 900000}}
		for i := 1; i < len(fields); i += 2 {
			x, e := strconv.ParseInt(fields[i], 10, 64)
			if e != nil {
				panic(e)
			}
			y, e := strconv.ParseInt(fields[i+1], 10, 64)
			if e != nil {
				panic(e)
			}
			r.min = point{min(r.min.x, x), min(r.min.y, y)}
			r.max = point{max(r.max.x, x), max(r.max.y, y)}
			r.points = append(r.points, point{x, y})
		}
		for x := r.min.x / 10000; x <= r.max.x/10000; x++ {
			for y := r.min.y / 10000; y <= r.max.y/10000; y++ {
				grid[point{x, y}] = append(grid[point{x, y}], r)
			}
		}
	}
	if s.Err() != nil {
		panic(s.Err())
	}
	return grid
})

func (r *ring) contains(p point) bool {
	if p.x < r.min.x || p.y < r.min.y || p.x > r.max.x || p.y > r.max.y {
		return false
	}
	in := false
	a := r.points[len(r.points)-1]
	for _, b := range r.points {
		if (a.y > p.y) != (b.y > p.y) && ((p.x-a.x)*(b.y-a.y) < (b.x-a.x)*(p.y-a.y)) == (b.y > a.y) {
			in = !in
		}
		a = b
	}
	return in
}

// Address returns the most specific matching administrative path, never a nearest-city guess.
func Address(lat, lon float64) string {
	if !(lat >= 0 && lat <= 56 && lon >= 72 && lon <= 138) {
		return ""
	}
	lat, lon = gcj(lat, lon)
	p := point{int64(math.Round(lon * 10000)), int64(math.Round(lat * 10000))}
	for _, r := range index()[point{p.x / 10000, p.y / 10000}] {
		if r.contains(p) {
			return r.name
		}
	}
	return ""
}

// Approximate WGS84 -> GCJ-02 projection for the lookup only. Keep the original GPS in SQLite.
func gcj(lat, lon float64) (float64, float64) {
	const rad = math.Pi / 180
	x, y := lon-105, lat-35
	sin := func(v float64) float64 { return math.Sin(v * math.Pi) }
	common := 20 * (sin(6*x) + sin(2*x))
	dy := -100 + 2*x + 3*y + 0.2*y*y + 0.1*x*y + 0.2*math.Sqrt(math.Abs(x)) +
		(common+20*sin(y)+40*sin(y/3)+160*sin(y/12)+320*sin(y/30))*2/3
	dx := 300 + x + 2*y + 0.1*x*x + 0.1*x*y + 0.1*math.Sqrt(math.Abs(x)) +
		(common+20*sin(x)+40*sin(x/3)+150*sin(x/12)+300*sin(x/30))*2/3
	const e = 0.00669342162296594323
	m := 1 - e*math.Pow(math.Sin(lat*rad), 2)
	scale := math.Sqrt(m) / (6378245 * rad)
	return lat + dy*scale*m/(1-e), lon + dx*scale/math.Cos(lat*rad)
}
