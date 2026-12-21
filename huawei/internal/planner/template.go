// Package planner renders path templates and plans exports.
package planner

import (
	"crypto/sha256"
	"encoding/hex"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/longbai/cloudphotos/huawei/internal/apperr"
	"github.com/longbai/cloudphotos/huawei/internal/model"
)

// Template variables.
var templateVars = map[string]bool{
	"year": true, "month": true, "day": true, "stem": true, "ext": true,
	"id": true, "role": true, "name": true, "type": true,
	"filename": true, "album": true, "place.name": true, "place.address": true, "latitude": true, "longitude": true, "title": true, "description": true, "keyword": true, "person": true, "label": true, "favorite": true, "size": true,
}

var aliases = map[string]string{
	"uuid": "id", "original_name": "stem", "original_filename": "filename", "photo.original_filename": "filename", "photo.filename": "filename", "photo.uuid": "id", "photo.latitude": "latitude", "photo.longitude": "longitude", "photo.original_filesize": "size",
	"created.year": "year", "created.mm": "month", "created.dd": "day",
}
var dateVars = map[string]bool{"year": true, "month": true, "day": true}
var dateLayout = map[string]string{"created.yy": "06", "created.date": "2006-01-02", "created.hour": "15", "created.min": "04", "created.sec": "05", "created.month": "January", "created.mon": "Jan", "created.dow": "Monday", "created.doy": "002"}

// UndatedDir replaces the directory of items without a capture date.
const UndatedDir = "Undated"

type token struct {
	lit        string
	isVar      bool
	fallback   string
	hasDefault bool
}

// Template is a parsed path template.
type Template struct {
	src     string
	tokens  []token
	hasDate bool
}

// ParseTemplate parses "{year}/{month}" style templates.
func ParseTemplate(src string) (*Template, error) {
	return parse(src, true)
}

// ParseText compiles a report template without filesystem path restrictions.
func ParseText(src string) (*Template, error) { return parse(src, false) }
func parse(src string, isPath bool) (*Template, error) {
	t := &Template{src: src}
	if isPath {
		if strings.HasPrefix(src, "/") || strings.HasPrefix(src, "~") {
			return nil, apperr.Usagef("template %q must be relative", src)
		}
		for i, seg := range strings.Split(src, "/") {
			if seg == ".." || seg == "." {
				return nil, apperr.Usagef("template %q must not contain %q segments", src, seg)
			}
			if i == 0 && strings.EqualFold(seg, ".huaweiphotos") {
				return nil, apperr.Usagef("template %q must not write into reserved directory .huaweiphotos", src)
			}
		}
	}
	s := src
	for s != "" {
		i := strings.IndexByte(s, '{')
		if i < 0 {
			t.tokens = append(t.tokens, token{lit: s})
			break
		}
		if i > 0 {
			t.tokens = append(t.tokens, token{lit: s[:i]})
		}
		j := strings.IndexByte(s[i:], '}')
		if j < 0 {
			return nil, apperr.Usagef("template %q: unclosed {", src)
		}
		name, fallback, hasDefault := strings.Cut(s[i+1:i+j], ",")
		if alias, ok := aliases[name]; ok {
			name = alias
		}
		if !isPath && name == "name" {
			name = "stem"
		}
		if !templateVars[name] && dateLayout[name] == "" {
			return nil, apperr.Usagef("template %q: unknown variable {%s}", src, name)
		}
		if (dateVars[name] || dateLayout[name] != "") && !hasDefault {
			t.hasDate = true
		}
		t.tokens = append(t.tokens, token{lit: name, isVar: true, fallback: fallback, hasDefault: hasDefault})
		s = s[i+j+1:]
	}
	if strings.Contains(src, "}") && strings.Count(src, "{") != strings.Count(src, "}") {
		return nil, apperr.Usagef("template %q: unbalanced braces", src)
	}
	return t, nil
}

// String returns the template source.
func (t *Template) String() string { return t.src }

// maxSegmentBytes leaves headroom under the 255-byte filesystem component limit.
const maxSegmentBytes = 200

// SanitizeSegment makes a value safe to use inside one path segment.
func SanitizeSegment(v string) string {
	v = norm.NFC.String(v)
	var b strings.Builder
	for _, r := range v {
		switch {
		case r == '/' || r == '\\' || r == ':' || r == '<' || r == '>' || r == '"' || r == '|' || r == '?' || r == '*' || r == 0 || unicode.IsControl(r):
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	s := strings.TrimRight(b.String(), ". ")
	if s == "" || s == "." || s == ".." {
		return "_"
	}
	if len(s) > maxSegmentBytes {
		sum := sha256.Sum256([]byte(s))
		suffix := "_" + hex.EncodeToString(sum[:4])
		cut := maxSegmentBytes - len(suffix)
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = strings.TrimRight(s[:cut], ". ") + suffix
	}
	return s
}

func varValue(name string, a *model.Asset, r *model.Resource) (string, bool) {
	d := a.Date()
	if layout := dateLayout[name]; layout != "" {
		t, err := time.Parse("2006-01-02T15:04:05", a.TakenLocal)
		if err != nil {
			return UndatedDir, false
		}
		return t.Format(layout), true
	}
	switch name {
	case "filename":
		return a.Name, a.Name != ""
	case "album":
		return strings.Join(a.AlbumNames, ","), len(a.AlbumNames) > 0
	case "place.name", "place.address":
		return strings.Join(a.Places, ","), len(a.Places) > 0
	case "keyword":
		return strings.Join(a.Keywords, ","), len(a.Keywords) > 0
	case "label":
		return strings.Join(a.Labels, ","), len(a.Labels) > 0
	case "person":
		return strings.Join(a.Persons, ","), len(a.Persons) > 0
	case "latitude", "longitude":
		v := a.Latitude
		if name == "longitude" {
			v = a.Longitude
		}
		if v != nil {
			return strconv.FormatFloat(*v, 'f', -1, 64), true
		}
	case "title", "description":
		v := a.Title
		if name == "description" {
			v = a.Description
		}
		if v != nil {
			return *v, *v != ""
		}
	case "size":
		if a.PrimarySize() >= 0 {
			return strconv.FormatInt(a.PrimarySize(), 10), true
		}
	case "favorite":
		if a.Favorite != nil {
			return strconv.FormatBool(*a.Favorite), true
		}

	case "year":
		if d == "" {
			return UndatedDir, false
		}
		return d[:4], true
	case "month":
		if d == "" {
			return UndatedDir, false
		}
		return d[5:7], true
	case "day":
		if d == "" {
			return UndatedDir, false
		}
		return d[8:10], true
	case "stem":
		return a.Stem(), true
	case "ext":
		if r == nil {
			return "", false
		}
		return r.Ext(), r.Ext() != ""
	case "id":
		return a.ID, true
	case "role":
		if r == nil {
			return model.RoleOriginal, true
		}
		return r.Role, true
	case "name":
		if r == nil {
			return a.Name, true
		}
		return r.Name, true
	case "type":
		return a.Type, true
	}
	return "", false
}

func (t *Template) Text(a *model.Asset) string {
	var b strings.Builder
	for _, tok := range t.tokens {
		if !tok.isVar {
			b.WriteString(tok.lit)
			continue
		}
		value, ok := varValue(tok.lit, a, a.Primary())
		if !ok {
			value = tok.fallback
		}
		b.WriteString(value)
	}
	return b.String()
}

func (t *Template) render(a *model.Asset, r *model.Resource) (string, []string) {
	var b strings.Builder
	var missing []string
	for _, tk := range t.tokens {
		if !tk.isVar {
			b.WriteString(norm.NFC.String(tk.lit))
			continue
		}
		v, ok := varValue(tk.lit, a, r)
		if !ok && tk.hasDefault {
			v, ok = tk.fallback, true
		}
		if !ok {
			field := tk.lit
			if dateVars[field] {
				field = "taken"
			}
			missing = appendUnique(missing, field)
		}
		b.WriteString(SanitizeSegment(v))
	}
	return b.String(), missing
}

func appendUnique(l []string, v string) []string {
	for _, x := range l {
		if x == v {
			return l
		}
	}
	return append(l, v)
}

// Renderer combines a directory and a filename template.
type Renderer struct {
	Dir  *Template
	File *Template
}

// NewRenderer parses both templates.
func NewRenderer(dirTpl, fileTpl string) (*Renderer, error) {
	d, err := ParseTemplate(dirTpl)
	if err != nil {
		return nil, err
	}
	if strings.Contains(fileTpl, "/") {
		return nil, apperr.Usagef("--filename template %q must not contain '/'", fileTpl)
	}
	f, err := ParseTemplate(fileTpl)
	if err != nil {
		return nil, err
	}
	return &Renderer{Dir: d, File: f}, nil
}

// SplitFull splits a full path template into directory and filename parts.
func SplitFull(full string) (*Renderer, error) {
	i := strings.LastIndexByte(full, '/')
	if i < 0 {
		return NewRenderer("", full)
	}
	return NewRenderer(full[:i], full[i+1:])
}

func (t *Template) canonical() string {
	var b strings.Builder
	for _, tok := range t.tokens {
		if !tok.isVar {
			b.WriteString(tok.lit)
			continue
		}
		b.WriteByte('{')
		b.WriteString(tok.lit)
		if tok.hasDefault {
			b.WriteByte(',')
			b.WriteString(tok.fallback)
		}
		b.WriteByte('}')
	}
	return b.String()
}

// Key identifies the normalized template pair for path stickiness.
func (r *Renderer) Key() string { return r.Dir.canonical() + "\x00" + r.File.canonical() }

// Render returns a clean relative path for one resource and the template fields that were missing.
func (r *Renderer) Render(a *model.Asset, res *model.Resource) (string, []string) {
	var dir string
	var missing []string
	if r.Dir.hasDate && a.Date() == "" {
		dir = UndatedDir
		missing = []string{"taken"}
	} else {
		dir, missing = r.Dir.render(a, res)
	}
	file, m2 := r.File.render(a, res)
	for _, m := range m2 {
		missing = appendUnique(missing, m)
	}
	file = strings.TrimRight(file, ". ")
	if file == "" {
		file = SanitizeSegment(a.ID)
	}
	return cleanRel(dir + "/" + file), missing
}

// RenderAsset renders every resource; resources of one asset that would collide get a role suffix.
func (r *Renderer) RenderAsset(a *model.Asset, resources []*model.Resource) ([]string, []string) {
	out := make([]string, len(resources))
	var missing []string
	seen := map[string]bool{}
	for i, res := range resources {
		p, m := r.Render(a, res)
		for _, x := range m {
			missing = appendUnique(missing, x)
		}
		if seen[PathKey(p)] {
			p = InsertSuffix(p, "_"+SanitizeSegment(res.Role))
		}
		seen[PathKey(p)] = true
		out[i] = p
	}
	return out, missing
}

func cleanRel(p string) string {
	var segs []string
	for _, s := range strings.Split(p, "/") {
		s = strings.TrimSpace(s)
		if s == "" || s == "." {
			continue
		}
		if s == ".." {
			s = "_"
		}
		segs = append(segs, s)
	}
	return strings.Join(segs, "/")
}

// PathKey is the comparison key for paths on case-insensitive, normalization-insensitive file systems.
func PathKey(rel string) string {
	return strings.ToLower(norm.NFC.String(rel))
}

// InsertSuffix inserts s before the extension of the last path element.
func InsertSuffix(rel, s string) string {
	dir, file := path.Split(rel)
	ext := path.Ext(file)
	if ext == file {
		ext = ""
	}
	return dir + strings.TrimSuffix(file, ext) + s + ext
}

// IDDigest returns a hex digest of the asset ID (plus optional salt) of length n.
func IDDigest(id, salt string, n int) string {
	h := sha256.Sum256([]byte(id + "\x00" + salt))
	s := hex.EncodeToString(h[:])
	if n > len(s) {
		n = len(s)
	}
	return s[:n]
}
