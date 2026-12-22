package mac

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/longbai/cloudphotos/apple2/dbfile"
)

// Reference copies a bookmarked original into the export staging directory.
// Even for trusted libraries, restrict access to a user-selected media root.
func (b *Bridge) Reference(id, root, dir string) (string, error) {
	db, err := dbfile.Open(b.Database, false)
	if err != nil {
		return "", err
	}
	defer db.Close()
	var table string
	if err = db.QueryRow("SELECT name FROM sqlite_master WHERE type='table' AND name IN ('ZASSET','ZGENERICASSET') LIMIT 1").Scan(&table); err != nil {
		return "", err
	}
	rows, err := db.Query("SELECT DISTINCT b.ZBOOKMARKDATA FROM "+table+" a JOIN ZINTERNALRESOURCE r ON r.ZASSET=a.Z_PK JOIN ZFILESYSTEMBOOKMARK b ON b.ZRESOURCE=r.Z_PK WHERE a.ZUUID=? AND b.ZBOOKMARKDATA IS NOT NULL LIMIT 2", id)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var data []byte
	if !rows.Next() {
		return "", errors.Join(errors.New("missing filesystem bookmark"), rows.Err())
	}
	if err = rows.Scan(&data); err != nil {
		return "", err
	}
	if rows.Next() {
		return "", errors.New("ambiguous filesystem bookmarks")
	}
	if err = rows.Err(); err != nil {
		return "", err
	}
	packet := filepath.Join(dir, "reference.bookmark")
	if err = os.WriteFile(packet, data, 0600); err != nil {
		return "", err
	}
	defer os.Remove(packet)
	result, err := b.run("reference", packet)
	if err != nil {
		return "", err
	}
	return stageReference(root, strings.TrimSuffix(string(result), "\n"), dir)
}

func stageReference(root, path, dir string) (string, error) {
	base, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	base, err = filepath.EvalSymlinks(base)
	if err != nil {
		return "", err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(base, path)
	if err != nil || !filepath.IsLocal(rel) {
		return "", errors.New("bookmark outside --reference-root")
	}
	f, err := os.OpenInRoot(base, rel)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("invalid referenced original")
	}
	dest := filepath.Join(dir, "external"+filepath.Ext(path))
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(out, f)
	return dest, errors.Join(err, out.Close())
}
