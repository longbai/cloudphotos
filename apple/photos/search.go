package photos

import (
	"database/sql"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"
)

type Terms struct {
	Text       []string `json:"text,omitempty"`
	Events     []string `json:"events,omitempty"`
	Activities []string `json:"activities,omitempty"`
	Labels     []string `json:"labels,omitempty"`
	Places     []string `json:"places,omitempty"`
	Country    string   `json:"country,omitempty"`
}
type searchIndex map[string]Terms

func (index searchIndex) add(id string, category int, text string) {
	text = strings.TrimSpace(strings.Trim(text, "\x00"))
	if text == "" || strings.HasPrefix(text, "PGSearchableText") {
		return
	}
	terms := index[id]
	switch category {
	case 1203, 1205, 4110, 4120:
		terms.Text = append(terms.Text, text)
	case 1800, 2240:
		terms.Events = append(terms.Events, text)
	case 1600, 2027, 4090:
		terms.Activities = append(terms.Activities, text)
	case 1500, 2024, 4000:
		if !slices.Contains(terms.Labels, text) {
			terms.Labels = append(terms.Labels, text)
		}
	case 1, 5, 7, 12, 2060, 2090, 2160:
		if !slices.Contains(terms.Places, text) {
			terms.Places = append(terms.Places, text)
		}
		if category == 12 || category == 2160 {
			terms.Country = text
		}
	default:
		return
	}
	index[id] = terms
}

func readSearch(path string) (searchIndex, error) {
	index := searchIndex{}
	for _, name := range []string{"psi.sqlite", "leo.sqlite"} {
		p := filepath.Join(filepath.Dir(path), "search", name)
		st, err := os.Stat(p)
		if os.IsNotExist(err) || err == nil && st.Size() == 0 {
			continue
		}
		if err != nil {
			return nil, err
		}
		db, err := openDatabase(p)
		if err != nil {
			return nil, err
		}
		defer db.Close()
		if name == "psi.sqlite" {
			err = index.psi(db)
		} else {
			err = index.leo(db)
		}
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", name, err)
		}
		for _, t := range index {
			slices.Sort(t.Places)
			slices.Sort(t.Labels)
		}
		return index, nil
	}
	return index, nil
}

func (index searchIndex) psi(db *sql.DB) error {
	rows, err := db.Query(`SELECT a.uuid_0,a.uuid_1,g.category,g.content_string
 FROM groups g JOIN ga ON ga.groupid=g.rowid JOIN assets a ON a.rowid=ga.assetid
 WHERE g.category IN (1,5,7,12,1500,2024,1203,1205,1800,1600,2027) AND g.content_string IS NOT NULL`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var lo, hi int64
		var category int
		var term string
		if err := rows.Scan(&lo, &hi, &category, &term); err != nil {
			return err
		}
		var id uuid.UUID
		binary.LittleEndian.PutUint64(id[:8], uint64(lo))
		binary.LittleEndian.PutUint64(id[8:], uint64(hi))
		index.add(strings.ToUpper(id.String()), category, term)
	}
	return rows.Err()
}

func (index searchIndex) leo(db *sql.DB) error {
	type entry struct {
		category int
		text     string
	}
	lexicon := map[uint32]entry{}
	rows, err := db.Query("SELECT lexeme_id,category,content FROM lexicon WHERE category IN (2060,2090,2160,4000,2240,4090,4110,4120) AND content IS NOT NULL")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id uint32
		var term entry
		if err := rows.Scan(&id, &term.category, &term.text); err != nil {
			return err
		}
		lexicon[id] = term
	}
	if err := rows.Err(); err != nil {
		return err
	}
	items, err := db.Query("SELECT identifier,lexeme_ids FROM items WHERE type=1 AND identifier IS NOT NULL")
	if err != nil {
		return err
	}
	defer items.Close()
	for items.Next() {
		var id string
		var keys []byte
		if err := items.Scan(&id, &keys); err != nil {
			return err
		}
		for len(keys) >= 4 {
			if t, ok := lexicon[binary.LittleEndian.Uint32(keys)]; ok {
				index.add(strings.ToUpper(id), t.category, t.text)
			}
			keys = keys[4:]
		}
	}
	return items.Err()
}
