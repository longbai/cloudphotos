package planner

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"math"
	"strings"

	"github.com/longbai/cloudphotos/huaweiphotos/internal/model"
)

// SidecarXMP renders a standard RDF/XMP sidecar mapping fields expressible in XMP.
func SidecarXMP(a *model.Asset, albumName func(id string) string) []byte {
	var buf bytes.Buffer
	buf.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	buf.WriteString(`<x:xmpmeta xmlns:x="adobe:ns:meta/">` + "\n")
	buf.WriteString(`  <rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">` + "\n")
	buf.WriteString(`    <rdf:Description rdf:about=""` + "\n")
	buf.WriteString(`      xmlns:xmp="http://ns.adobe.com/xap/1.0/"` + "\n")
	if a.Latitude != nil && a.Longitude != nil {
		buf.WriteString(`      xmlns:exif="http://ns.adobe.com/exif/1.0/"` + "\n")
	}
	buf.WriteString(`      xmlns:dc="http://purl.org/dc/elements/1.1/"` + "\n")
	buf.WriteString(`      xmlns:photoshop="http://ns.adobe.com/photoshop/1.0/"` + "\n")
	buf.WriteString(`      xmlns:Iptc4xmpExt="http://iptc.org/std/Iptc4xmpExt/2008-02-29/"` + "\n")
	buf.WriteString(`      xmlns:Iptc4xmpCore="http://iptc.org/std/Iptc4xmpCore/1.0/xmlns/">` + "\n")

	if a.Latitude != nil && a.Longitude != nil {
		writeXMLElem(&buf, "      ", "exif:GPSLatitude", gpsText(*a.Latitude, "NS"))
		writeXMLElem(&buf, "      ", "exif:GPSLongitude", gpsText(*a.Longitude, "EW"))
		if a.InferredGPS {
			writeXMLElem(&buf, "      ", "exif:GPSProcessingMethod", "INTERPOLATED")
		}
	}
	if a.TakenLocal != "" {
		ts := a.TakenLocal + a.TakenOffset
		writeXMLElem(&buf, "      ", "xmp:CreateDate", ts)
		writeXMLElem(&buf, "      ", "photoshop:DateCreated", ts)
	}
	if a.Favorite != nil && *a.Favorite {
		writeXMLElem(&buf, "      ", "xmp:Rating", "5")
	}
	if a.Title != nil && *a.Title != "" {
		buf.WriteString("      <dc:title><rdf:Alt><rdf:li xml:lang=\"x-default\">")
		_ = xml.EscapeText(&buf, []byte(*a.Title))
		buf.WriteString("</rdf:li></rdf:Alt></dc:title>\n")
	}
	if a.Description != nil && *a.Description != "" {
		buf.WriteString("      <dc:description><rdf:Alt><rdf:li xml:lang=\"x-default\">")
		_ = xml.EscapeText(&buf, []byte(*a.Description))
		buf.WriteString("</rdf:li></rdf:Alt></dc:description>\n")
	}

	var subjects []string
	seen := map[string]bool{}
	addSub := func(s string) {
		s = strings.TrimSpace(s)
		if s != "" && !seen[s] {
			seen[s] = true
			subjects = append(subjects, s)
		}
	}
	for _, k := range a.Keywords {
		addSub(k)
	}
	for _, l := range a.Labels {
		addSub(l)
	}
	for _, id := range a.AlbumIDs {
		addSub(albumName(id))
	}
	if len(subjects) > 0 {
		writeRDFBag(&buf, "      ", "dc:subject", subjects)
	}
	if len(a.Persons) > 0 {
		writeRDFBag(&buf, "      ", "Iptc4xmpExt:PersonInImage", a.Persons)
	}
	if len(a.Places) > 0 {
		writeXMLElem(&buf, "      ", "Iptc4xmpCore:Location", strings.Join(a.Places, ", "))
	}

	buf.WriteString("    </rdf:Description>\n")
	buf.WriteString("  </rdf:RDF>\n")
	buf.WriteString("</x:xmpmeta>\n")
	return buf.Bytes()
}

func writeXMLElem(buf *bytes.Buffer, indent, tag, val string) {
	fmt.Fprintf(buf, "%s<%s>", indent, tag)
	_ = xml.EscapeText(buf, []byte(val))
	fmt.Fprintf(buf, "</%s>\n", tag)
}

func writeRDFBag(buf *bytes.Buffer, indent, tag string, vals []string) {
	fmt.Fprintf(buf, "%s<%s><rdf:Bag>\n", indent, tag)
	for _, v := range vals {
		fmt.Fprintf(buf, "%s  <rdf:li>", indent)
		_ = xml.EscapeText(buf, []byte(v))
		buf.WriteString("</rdf:li>\n")
	}
	fmt.Fprintf(buf, "%s</rdf:Bag></%s>\n", indent, tag)
}

func gpsText(v float64, directions string) string {
	dir := directions[0]
	if v < 0 {
		dir = directions[1]
	}
	units := int64(math.Round(math.Abs(v) * 60000000))
	return fmt.Sprintf("%d,%d.%06d%c", units/60000000, units/1000000%60, units%1000000, dir)
}
