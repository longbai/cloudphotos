package exporter

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/longbai/cloudphotos/apple/photos"
	"github.com/ncruces/go-strftime"
)

// splitTop ignores delimiters inside a nested default or conditional.
func splitTop(s string, sep rune) (string, string, bool) {
	depth := 0
	for i, c := range s {
		switch c {
		case '{', '(':
			depth++
		case '}', ')':
			depth--
		}
		if c == sep && depth == 0 {
			return s[:i], s[i+1:], true
		}
	}
	return s, "", false
}

func Render(pattern string, a photos.Asset) (string, error) {
	return render(pattern, a, true)
}

// RenderText preserves punctuation for metadata fields.
func RenderText(pattern string, a photos.Asset) (string, error) { return render(pattern, a, false) }
func render(pattern string, a photos.Asset, sanitize bool) (string, error) {
	var out strings.Builder
	for len(pattern) > 0 {
		i := strings.IndexAny(pattern, "{}")
		if i < 0 {
			out.WriteString(pattern)
			break
		}
		if pattern[i] == '}' {
			return "", errors.New("unexpected } in template")
		}
		out.WriteString(pattern[:i])
		level := 1
		j := i + 1
		for ; j < len(pattern) && level != 0; j++ {
			if pattern[j] == '{' {
				level++
			} else if pattern[j] == '}' {
				level--
			}
		}
		if level != 0 {
			return "", errors.New("missing } in template")
		}
		expr := pattern[i+1 : j-1]
		value, err := field(expr, a, sanitize)
		if err != nil {
			return "", err
		}
		pattern = pattern[j:]
		if !sanitize {
			out.WriteString(value)
			continue
		}
		out.WriteString(strings.NewReplacer("/", "_", "\\", "_", ":", "_", "\x00", "_").Replace(value))
	}
	return out.String(), nil
}

func field(expr string, a photos.Asset, sanitize bool) (string, error) {
	key, alt, hasDefault := splitTop(expr, ',')
	key, yes, conditional := splitTop(key, '?')
	parts := strings.Split(key, "|")
	var value string
	base := parts[0]
	if strings.HasPrefix(base, "created.strftime(") && strings.HasSuffix(base, ")") {
		value = strftime.Format(base[17:len(base)-1], a.Date)
	} else if strings.HasPrefix(base, "exif.") {
		for k, v := range a.Exif {
			if strings.EqualFold(k, base[5:]) && v != nil {
				value = fmt.Sprint(v)
			}
		}
	} else {
		switch parts[0] {
		case "added":
			if !a.Added.IsZero() {
				value = a.Added.Format("2006-01-02")
			}
		case "width":
			value = strconv.Itoa(a.Width)
		case "height":
			value = strconv.Itoa(a.Height)
		case "rating":
			value = strconv.Itoa(a.Rating)
		case "uti":
			value = a.UTI
		case "text":
			value = strings.Join(a.Text, ", ")
		case "event":
			value = strings.Join(a.Events, ", ")
		case "activity":
			value = strings.Join(a.Activities, ", ")
		case "uuid":
			value = a.UUID
		case "title":
			value = a.Title
		case "description":
			value = a.Description
		case "original_name", "name":
			value = strings.TrimSuffix(a.Filename, filepath.Ext(a.Filename))
		case "original_filename":
			value = a.Filename
		case "ext":
			value = strings.TrimPrefix(filepath.Ext(a.Filename), ".")
		case "label":
			value = strings.Join(a.Labels, ", ")
		case "place":
			value = strings.Join(a.Places, ", ")
		case "place.name.country":
			value = a.Country
		case "folder_album":
			value = strings.Join(a.FolderAlbums, ", ")
		case "album":
			value = strings.Join(a.Albums, ", ")
		case "keyword":
			value = strings.Join(a.Keywords, ", ")
		case "person":
			value = strings.Join(a.Persons, ", ")
		case "favorite":
			if a.Favorite {
				value = "favorite"
			}
		case "edited":
			if a.Edited {
				value = "edited"
			}
		case "live":
			if a.Live {
				value = "live"
			}
		case "resource":
			value = a.Resource
		case "created", "created.date":
			value = a.Date.Format("2006-01-02")
		case "created.year":
			value = a.Date.Format("2006")
		case "created.mm":
			value = a.Date.Format("01")
		case "created.dd":
			value = a.Date.Format("02")
		case "created.month":
			value = a.Date.Format("January")
		case "created.hour":
			value = a.Date.Format("15")
		case "created.minute":
			value = a.Date.Format("04")
		case "created.second":
			value = a.Date.Format("05")
		default:
			return "", fmt.Errorf("unsupported field %q", parts[0])
		}
	}
	for _, f := range parts[1:] {
		switch f {
		case "lower":
			value = strings.ToLower(value)
		case "upper":
			value = strings.ToUpper(value)
		case "strip":
			value = strings.TrimSpace(value)
		default:
			name, arg, ok := strings.Cut(f, "(")
			if !ok || !strings.HasSuffix(arg, ")") {
				return "", fmt.Errorf("unsupported filter %q", f)
			}
			arg = strings.TrimSuffix(arg, ")")
			switch name {
			case "replace":
				old, newText, ok := strings.Cut(arg, ",")
				if !ok {
					return "", errors.New("replace requires two arguments")
				}
				value = strings.ReplaceAll(value, old, newText)
			case "regex":
				pattern, replacement, _ := strings.Cut(arg, ",")
				re, err := regexp.Compile(pattern)
				if err != nil {
					return "", err
				}
				value = re.ReplaceAllString(value, replacement)
			case "filter":
				var kept []string
				for _, item := range strings.Split(value, ", ") {
					if strings.HasPrefix(item, strings.TrimPrefix(arg, "startswith ")) {
						kept = append(kept, item)
					}
				}
				value = strings.Join(kept, ", ")
			case "join":
				value = strings.ReplaceAll(value, ", ", arg)
			case "truncate":
				n, err := strconv.Atoi(arg)
				if err != nil || n < 0 {
					return "", errors.New("invalid truncate length")
				}
				r := []rune(value)
				value = string(r[:min(n, len(r))])
			default:
				return "", fmt.Errorf("unsupported filter %q", f)
			}
		}
	}
	if conditional && value != "" {
		return render(yes, a, sanitize)
	}
	if value == "" && hasDefault {
		return render(alt, a, sanitize)
	}
	return value, nil
}

func (o Options) target(a photos.Asset) (string, error) {
	dir, err := Render(o.Directory, a)
	if err != nil {
		return "", err
	}
	if o.Dated {
		dir = a.Date.Format("2006/01/02")
	}
	ext := filepath.Ext(a.Filename)
	stem := strings.TrimSuffix(a.Filename, ext)
	if o.Name != "" {
		stem, err = Render(o.Name, a)
		if err != nil {
			return "", err
		}
	}
	if a.Resource != "original" && a.Resource != "" {
		ext = filepath.Ext(a.Path)
		if a.Resource == "edited" || a.Resource == "edited-live" {
			stem += o.EditedSuffix
		}
	}
	if o.transform(a) {
		ext = ".jpg"
		if o.JPEGExt != "" {
			ext = "." + o.JPEGExt
		}
		if a.Resource == "thumbnail" || a.Resource == "preview" {
			stem += "_" + a.Resource
		}
	}
	name := stem + ext
	if stem == "" || !filepath.IsLocal(name) || name == "." || name == ".." || filepath.Base(name) != name || dir != "" && !filepath.IsLocal(dir) {
		return "", fmt.Errorf("unsafe or empty export path %q / %q", dir, name)
	}
	return filepath.Join(dir, name), nil
}

// An exact collection token means one directory per value. Other templates
// interpolate the joined values into a single component.
func (o Options) directories(a photos.Asset) []string {
	var values []string
	switch o.Directory {
	case "{folder_album}":
		values = a.FolderAlbums
	case "{album}":
		values = a.Albums
	case "{keyword}":
		values = a.Keywords
	case "{person}":
		values = a.Persons
	case "{label}":
		values = a.Labels
	default:
		return []string{o.Directory}
	}
	if len(values) == 0 {
		return []string{"_unknown"}
	}
	var result []string
	for _, v := range values {
		if o.Directory != "{folder_album}" {
			v = strings.ReplaceAll(v, "/", "_")
		}
		parts := strings.Split(v, "/")
		for i, s := range parts {
			if s == "" || s == "." || s == ".." {
				s = "_"
			}
			parts[i] = strings.NewReplacer("{", "_", "}", "_", "\\", "_", ":", "_").Replace(s)
		}
		result = append(result, filepath.Join(parts...))
	}
	return result
}
