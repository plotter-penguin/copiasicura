package main

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func w(t *testing.T, p, s string, mt time.Time) {
	os.MkdirAll(filepath.Dir(p), 0o777)
	if err := os.WriteFile(p, []byte(s), 0o666); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(p, mt, mt)
}
func r(p string) string { b, _ := os.ReadFile(p); return string(b) }

func TestCopia(t *testing.T) {
	base := t.TempDir()
	src, dst := filepath.Join(base, "src"), filepath.Join(base, "dst")
	now := time.Now().Truncate(time.Second)
	old := now.Add(-48 * time.Hour)
	w(t, filepath.Join(src, "nuovo.txt"), "N", now)
	w(t, filepath.Join(src, "sub/a/prof.txt"), "P", now)
	os.MkdirAll(filepath.Join(src, "vuota"), 0o777)
	w(t, filepath.Join(src, "agg.txt"), "NUOVA", now)
	w(t, filepath.Join(dst, "agg.txt"), "vecchia", old)
	w(t, filepath.Join(src, "rec.txt"), "orig", old)
	w(t, filepath.Join(dst, "rec.txt"), "dest piu recente", now)
	w(t, filepath.Join(src, "ug.txt"), "x", now)
	w(t, filepath.Join(dst, "ug.txt"), "x", now.Add(time.Second))
	w(t, filepath.Join(src, "dub.txt"), "abc", now)
	w(t, filepath.Join(dst, "dub.txt"), "abcdef", now)
	w(t, filepath.Join(src, "legale.txt"), "z", now)
	w(t, filepath.Join(dst, "legale.txt"), "z", now.Add(-time.Hour))
	w(t, filepath.Join(dst, "solo_dest.txt"), "resta", old)
	os.Symlink(filepath.Join(src, "nuovo.txt"), filepath.Join(src, "link"))

	if err := ControllaCartelle(src, dst); err != nil {
		t.Fatal(err)
	}
	if ControllaCartelle(src, filepath.Join(src, "sub")) == nil {
		t.Fatal("dest dentro origine non bloccata")
	}
	if ControllaCartelle(src, src) == nil {
		t.Fatal("stessa cartella")
	}

	var stop atomic.Bool
	p, err := Analizza(src, dst, &stop, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("nuovi %d agg %d ug %d rec %d dub %d avvisi %v", p.NNuovi, p.NAggiorna, p.NUguali, p.NDestRec, p.NDubbi, p.Avvisi)
	if p.NNuovi != 2 || p.NAggiorna != 1 || p.NUguali != 2 || p.NDestRec != 1 || p.NDubbi != 1 {
		t.Fatal("piano errato")
	}
	srcSnap := snapshot(src)
	es := Esegui(p, &stop, func(s string) { t.Log(s) }, func(int64) {})
	if es.Errori != 0 || es.Copiati != 2 || es.Aggiornati != 1 {
		t.Fatalf("%+v", es)
	}
	if r(filepath.Join(dst, "agg.txt")) != "NUOVA" {
		t.Fatal("non aggiornato")
	}
	if r(filepath.Join(dst, "rec.txt")) != "dest piu recente" {
		t.Fatal("dest recente toccata")
	}
	if r(filepath.Join(dst, "dub.txt")) != "abcdef" {
		t.Fatal("dubbio toccato")
	}
	if r(filepath.Join(dst, "solo_dest.txt")) != "resta" {
		t.Fatal("cancellato!")
	}
	if r(filepath.Join(dst, "sub/a/prof.txt")) != "P" {
		t.Fatal("sottocartella")
	}
	if fi, e := os.Stat(filepath.Join(dst, "vuota")); e != nil || !fi.IsDir() {
		t.Fatal("cartella vuota")
	}
	if fi, _ := os.Stat(filepath.Join(dst, "agg.txt")); !fi.ModTime().Equal(now) {
		t.Fatal("data non mantenuta")
	}
	if snapshot(src) != srcSnap {
		t.Fatal("ORIGINE MODIFICATA")
	}
	// seconda passata: niente da fare
	p2, _ := Analizza(src, dst, &stop, nil)
	if p2.NNuovi != 0 || p2.NAggiorna != 0 {
		t.Fatal("seconda passata non vuota")
	}
	m, _ := filepath.Glob(filepath.Join(dst, "*"+tmpSuffix))
	if len(m) > 0 {
		t.Fatal("temp rimasti")
	}
}

func snapshot(d string) string {
	s := ""
	filepath.Walk(d, func(p string, i os.FileInfo, e error) error {
		s += p + i.ModTime().String() + "\n"
		return nil
	})
	return s
}
