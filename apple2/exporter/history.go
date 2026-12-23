package exporter

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/longbai/cloudphotos/apple2/photos"
)

type Event struct {
	Run      string `json:"run"`
	UUID     string `json:"uuid"`
	Resource string `json:"resource"`
	Status   string `json:"status"`
	Path     string `json:"path"`
	Error    string `json:"error,omitempty"`
}

// History lists recorded export events, optionally limited to unresolved errors.
func History(dest string, failures bool, visit func(Event) error) error {
	db, err := catalog(dest, false)
	if err != nil {
		return err
	}
	defer db.Close()
	q := "SELECT run,uuid,resource,status,path,error FROM applephotos_history"
	if failures {
		q += " WHERE status IN ('error','missing') AND rowid IN (SELECT max(rowid) FROM applephotos_history GROUP BY uuid,resource)"
	}
	rows, err := db.Query(q + " ORDER BY rowid")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.Run, &e.UUID, &e.Resource, &e.Status, &e.Path, &e.Error); err != nil {
			return err
		}
		if err := visit(e); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (j *journal) enable(dest string, o Options) error {
	if o.Dry || !o.Catalog {
		return nil
	}
	if err := os.MkdirAll(dest, 0755); err != nil {
		return err
	}
	db, err := catalog(dest, true)
	if err != nil {
		return err
	}
	j.db = db
	j.run = time.Now().UTC().Format(time.RFC3339Nano)
	_, err = db.Exec("CREATE TABLE IF NOT EXISTS applephotos_history(run TEXT, uuid TEXT,resource TEXT,status TEXT,path TEXT,error TEXT)")
	return err
}
func (j *journal) close() error {
	var err error
	if j.file != nil {
		err = j.file.Close()
	}
	if j.db != nil {
		err = errors.Join(err, j.db.Close())
	}
	return err
}

func (j *journal) track(dst *os.Root, rel string, a photos.Asset, sidecar string) error {
	if j.db == nil {
		return nil
	}
	return record(j.db, dst, rel, a, sidecar)
}

func (j *journal) insert(a photos.Asset, status, path, msg string) error {
	if j.db == nil {
		return nil
	}
	_, err := j.db.Exec("INSERT INTO applephotos_history VALUES(?,?,?,?,?,?)", j.run, a.UUID, a.Resource, status, path, msg)
	if err != nil {
		return fmt.Errorf("record export history: %w", err)
	}
	return nil
}
