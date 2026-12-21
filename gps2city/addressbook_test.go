package gps2city

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestInitialize(t *testing.T) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	w, err := z.Create("cities15000.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []string{
		"1\tBangkok\tBangkok\t曼谷,Krung Thep\t13.75398\t100.50144\tP\tPPLC\tTH",
		"2\tKuala Lumpur\tKuala Lumpur\t吉隆坡\t3.1412\t101.68653\tP\tPPLC\tMY",
		"3\tLake\tLake\t\t3.1412\t101.68653\tH\tLK\tMY",
	} {
		io.WriteString(w, row+strings.Repeat("\t", 10)+"\n")
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	requests := 0
	client := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		requests++
		if !strings.HasPrefix(req.UserAgent(), "Mozilla/5.0 ") {
			t.Fatal("missing browser User-Agent")
		}
		if req.URL.String() != citiesURL {
			t.Fatalf("unexpected URL %s", req.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(buf.Bytes()))}, nil
	})}
	dir := t.TempDir()
	for i, file := range []string{"a.db", "a.db", "b.db"} {
		db := filepath.Join(dir, file)
		n, err := initialize(context.Background(), db, "", filepath.Join(dir, "cache"), client)
		if err != nil || requests != 1 || n != []int{2, 0, 2}[i] {
			t.Fatalf("%d %d %v", n, requests, err)
		}
		b, err := Open(db)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"曼谷", "bangkok", "KRUNG  THEP", "吉隆坡", "Kuala Lumpur"} {
			matches, err := b.Lookup(name)
			if err != nil || len(matches) != 1 {
				t.Fatalf("%s: %v %v", name, matches, err)
			}
			p, err := b.Reverse(matches[0].Lat, matches[0].Lon)
			if err != nil || p == nil || *p != matches[0] {
				t.Fatal(p, err)
			}
			zh, en := p.Countries()
			if zh+en != "泰国Thailand" && zh+en != "马来西亚Malaysia" {
				t.Fatal(zh, en)
			}
		}
		b.Close()
	}
}

func TestCSVAtomic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "places #1.sqlite")
	header := "name_zh,name_en,lat,lng,radius_m,aliases\n"
	data := header + "东,East,1,179.999,500,shared\n西,West,1,-179.997,500,shared\n"
	invalid := data + "错,Bad,NaN,20,500,broken\n"
	if _, err := ImportCSV(path, strings.NewReader(invalid)); err == nil {
		t.Fatal("accepted bad file")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("published invalid file")
	}
	for range 2 {
		if _, err := ImportCSV(path, strings.NewReader(data)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ImportCSV(path, strings.NewReader(strings.ReplaceAll(invalid, "shared", "changed"))); err == nil {
		t.Fatal("no rollback")
	}
	b, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	matches, err := b.Lookup("shared")
	if err != nil || len(matches) != 2 {
		t.Fatal(matches, err)
	}
	p, err := b.Reverse(1, -180)
	if err != nil || p == nil || p.EN != "East" {
		t.Fatal(p, err)
	}
	if p, err = b.Reverse(20, -180); err != nil || p != nil {
		t.Fatal(p, err)
	}
}
