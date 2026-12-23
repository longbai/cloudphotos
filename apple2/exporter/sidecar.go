package exporter

import (
	"encoding/json"
	"encoding/xml"
	"strings"
	"time"

	"github.com/longbai/cloudphotos/apple2/photos"
)

func sidecarData(kind string, a photos.Asset) ([]byte, error) {
	if kind == "json" {
		b, err := json.Marshal(a)
		return append(b, '\n'), err
	}
	var b strings.Builder
	escape := func(s string) { _ = xml.EscapeText(&b, []byte(s)) }
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<x:xmpmeta xmlns:x="adobe:ns:meta/">
<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">
<rdf:Description rdf:about="" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:xmp="http://ns.adobe.com/xap/1.0/">
<dc:identifier>`)
	escape(a.UUID)
	b.WriteString("</dc:identifier>")
	if a.DateSource != "unknown" {
		b.WriteString("<xmp:CreateDate>" + a.Date.Format(time.RFC3339) + "</xmp:CreateDate>")
	}
	for _, v := range []struct{ key, text string }{{"title", a.Title}, {"description", a.Description}} {
		b.WriteString("<dc:" + v.key + `><rdf:Alt><rdf:li xml:lang="x-default">`)
		escape(v.text)
		b.WriteString("</rdf:li></rdf:Alt></dc:" + v.key + ">")
	}
	b.WriteString("<dc:subject><rdf:Bag>")
	for _, k := range a.Keywords {
		b.WriteString("<rdf:li>")
		escape(k)
		b.WriteString("</rdf:li>")
	}
	b.WriteString("</rdf:Bag></dc:subject></rdf:Description></rdf:RDF></x:xmpmeta>\n")
	return []byte(b.String()), nil
}
