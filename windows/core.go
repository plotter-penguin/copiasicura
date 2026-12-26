// CopiaSicura - motore di copia unidirezionale.
// Regole: l'origine viene SOLO letta; in destinazione nessun file viene mai
// cancellato; un file esistente viene sostituito solo se quello in origine
// e' piu' recente.
package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

const tmpSuffix = ".copiasicura_tmp"

// tolleranza sulle date: FAT32 (chiavette USB) memorizza i secondi a passi di 2
const tolleranza = 2 * time.Second

type Azione int

const (
	Nuovo       Azione = iota // non esiste in destinazione -> copia
	Aggiorna                  // origine piu' recente -> sovrascrive
	Uguale                    // stessa data -> nulla
	DestRecente               // destinazione piu' recente -> non toccato
	Dubbio                    // stessa data ma dimensione diversa -> non toccato, segnalato
	Conflitto                 // file/cartella con lo stesso nome -> errore
)

type Voce struct {
	Rel      string
	Src, Dst string
	Size     int64
	DstSize  int64
	ModTime  time.Time
	Azione   Azione
	Nota     string
}

type Piano struct {
	Origine, Destinazione string
	Voci                  []Voce
	Cartelle              []string // cartelle da creare in destinazione (relative)
	Avvisi                []string
	NNuovi, NAggiorna     int
	NUguali, NDestRec     int
	NDubbi, NConflitti    int
	BytesNuovi, BytesAgg  int64
	BytesSostituiti       int64
	MaxAgg                int64
}

func (p *Piano) BytesDaScrivere() int64 { return p.BytesNuovi + p.BytesAgg }

// Spazio necessario: nuovi + differenza degli aggiornati + il file temporaneo piu' grande
func (p *Piano) SpazioNecessario() int64 {
	n := p.BytesNuovi + p.BytesAgg - p.BytesSostituiti + p.MaxAgg
	if n < 0 {
		n = 0
	}
	return n
}

var cartelleSistema = map[string]bool{
	"system volume information": true,
	"$recycle.bin":              true,
	"recycler":                  true,
	"$recycled":                 true,
}

func normalizza(p string) string {
	a, err := filepath.Abs(p)
	if err != nil {
		a = p
	}
	a = filepath.Clean(a)
	return strings.ToLower(a)
}

func dentro(figlio, padre string) bool {
	if figlio == padre {
		return true
	}
	sep := string(filepath.Separator)
	if !strings.HasSuffix(padre, sep) {
		padre += sep
	}
	return strings.HasPrefix(figlio, padre)
}

// ControllaCartelle verifica che le due cartelle siano utilizzabili.
func ControllaCartelle(src, dst string) error {
	src = strings.TrimSpace(src)
	dst = strings.TrimSpace(dst)
	if src == "" || dst == "" {
		return errors.New("Selezionare sia la cartella di origine che quella di destinazione.")
	}
	si, err := os.Stat(src)
	if err != nil || !si.IsDir() {
		return fmt.Errorf("La cartella di origine non esiste o non e' raggiungibile:\n%s", src)
	}
	di, err := os.Stat(dst)
	if err != nil || !di.IsDir() {
		return fmt.Errorf("La cartella di destinazione non esiste o non e' raggiungibile:\n%s", dst)
	}
	ns, nd := normalizza(src), normalizza(dst)
	if ns == nd || os.SameFile(si, di) {
		return errors.New("Origine e destinazione sono la stessa cartella.")
	}
	if dentro(nd, ns) {
		return errors.New("La destinazione si trova DENTRO l'origine: non e' consentito\n(i file verrebbero ricopiati all'infinito).")
	}
	if dentro(ns, nd) {
		return errors.New("L'origine si trova DENTRO la destinazione: non e' consentito.")
	}
	return nil
}

// stessaOraConLegale: le chiavette FAT salvano l'ora locale, per cui dopo il
// cambio ora legale/solare un file identico puo' risultare spostato di 1 ora.
func stessaOraConLegale(d time.Duration, s1, s2 int64) bool {
	if s1 != s2 {
		return false
	}
	if d < 0 {
		d = -d
	}
	return d >= time.Hour-tolleranza && d <= time.Hour+tolleranza
}

// Analizza confronta origine e destinazione senza modificare nulla.
func Analizza(src, dst string, stop *atomic.Bool, stato func(string)) (*Piano, error) {
	src = filepath.Clean(strings.TrimSpace(src))
	dst = filepath.Clean(strings.TrimSpace(dst))
	p := &Piano{Origine: src, Destinazione: dst}
	conta := 0
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if stop != nil && stop.Load() {
			return errors.New("operazione interrotta dall'utente")
		}
		rel, rerr := filepath.Rel(src, path)
		if rerr != nil {
			return nil
		}
		if err != nil {
			p.Avvisi = append(p.Avvisi, fmt.Sprintf("Non leggibile, saltato: %s (%v)", rel, err))
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if rel == "." {
			return nil
		}
		if d.IsDir() {
			if cartelleSistema[strings.ToLower(d.Name())] {
				return fs.SkipDir
			}
			dp := filepath.Join(dst, rel)
			if fi, e := os.Lstat(dp); e == nil {
				if !fi.IsDir() {
					p.NConflitti++
					p.Avvisi = append(p.Avvisi, fmt.Sprintf("CONFLITTO: in destinazione esiste un FILE con il nome della cartella %s - cartella saltata", rel))
					return fs.SkipDir
				}
			} else {
				p.Cartelle = append(p.Cartelle, rel)
			}
			return nil
		}
		if !d.Type().IsRegular() {
			p.Avvisi = append(p.Avvisi, "Collegamento/elemento speciale non copiato: "+rel)
			return nil
		}
		if strings.HasSuffix(strings.ToLower(d.Name()), tmpSuffix) {
			return nil
		}
		info, e := d.Info()
		if e != nil {
			p.Avvisi = append(p.Avvisi, fmt.Sprintf("Non leggibile, saltato: %s (%v)", rel, e))
			return nil
		}
		v := Voce{Rel: rel, Src: path, Dst: filepath.Join(dst, rel), Size: info.Size(), ModTime: info.ModTime()}
		if di, e := os.Lstat(v.Dst); e != nil {
			if os.IsNotExist(e) {
				v.Azione = Nuovo
			} else {
				v.Azione = Conflitto
				v.Nota = e.Error()
			}
		} else if di.IsDir() {
			v.Azione = Conflitto
			v.Nota = "in destinazione esiste una CARTELLA con lo stesso nome"
		} else {
			v.DstSize = di.Size()
			diff := info.ModTime().Sub(di.ModTime())
			switch {
			case stessaOraConLegale(diff, info.Size(), di.Size()):
				v.Azione = Uguale
			case diff > tolleranza:
				v.Azione = Aggiorna
			case diff < -tolleranza:
				v.Azione = DestRecente
			case info.Size() != di.Size():
				v.Azione = Dubbio
				v.Nota = fmt.Sprintf("stessa data ma dimensione diversa (origine %s, destinazione %s)", FormatBytes(info.Size()), FormatBytes(di.Size()))
			default:
				v.Azione = Uguale
			}
		}
		switch v.Azione {
		case Nuovo:
			p.NNuovi++
			p.BytesNuovi += v.Size
			p.Voci = append(p.Voci, v)
		case Aggiorna:
			p.NAggiorna++
			p.BytesAgg += v.Size
			p.BytesSostituiti += v.DstSize
			if v.Size > p.MaxAgg {
				p.MaxAgg = v.Size
			}
			p.Voci = append(p.Voci, v)
		case Uguale:
			p.NUguali++
		case DestRecente:
			p.NDestRec++
			p.Voci = append(p.Voci, v)
		case Dubbio:
			p.NDubbi++
			p.Voci = append(p.Voci, v)
		case Conflitto:
			p.NConflitti++
			p.Voci = append(p.Voci, v)
		}
		conta++
		if stato != nil && conta%200 == 0 {
			stato(fmt.Sprintf("Analisi in corso... %d file esaminati", conta))
		}
		return nil
	})
	if stato != nil {
		stato(fmt.Sprintf("Analisi completata: %d file esaminati", conta))
	}
	return p, err
}

// Risultato dell'esecuzione
type Esito struct {
	Copiati, Aggiornati, Errori int
	Bytes                       int64
	Interrotto                  bool
}

// copiaFile copia src su dst passando per un file temporaneo: se la copia si
// interrompe (chiavetta scollegata, ecc.) il file gia' presente in
// destinazione resta intatto.
func copiaFile(v Voce, buf []byte, stop *atomic.Bool, avanz func(int64)) error {
	in, err := os.Open(v.Src) // apertura in sola lettura
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := v.Dst + tmpSuffix
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o666)
	if err != nil {
		return err
	}
	pulisci := func() { out.Close(); os.Remove(tmp) } // rimuove solo il proprio file temporaneo
	for {
		if stop.Load() {
			pulisci()
			return errInterrotto
		}
		n, rerr := in.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				pulisci()
				return werr
			}
			avanz(int64(n))
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			pulisci()
			return rerr
		}
	}
	if err := out.Sync(); err != nil {
		pulisci()
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	_ = os.Chtimes(tmp, v.ModTime, v.ModTime) // mantiene la data originale
	// Controllo di sicurezza: se nel frattempo in destinazione e' comparso un file piu' recente, non lo si tocca
	if di, e := os.Stat(v.Dst); e == nil && di.ModTime().Sub(v.ModTime) > tolleranza {
		os.Remove(tmp)
		return errors.New("nel frattempo il file in destinazione e' diventato piu' recente - non sovrascritto")
	}
	if err := os.Rename(tmp, v.Dst); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

var errInterrotto = errors.New("interrotto")

// Esegui applica il piano. log riceve i messaggi, avanz i byte scritti.
func Esegui(p *Piano, stop *atomic.Bool, log func(string), avanz func(int64)) Esito {
	var es Esito
	for _, c := range p.Cartelle {
		if stop.Load() {
			es.Interrotto = true
			return es
		}
		if err := os.MkdirAll(filepath.Join(p.Destinazione, c), 0o777); err != nil {
			es.Errori++
			log(fmt.Sprintf("ERRORE creazione cartella %s: %v", c, err))
		}
	}
	buf := make([]byte, 1<<20)
	consecutivi := 0
	for _, v := range p.Voci {
		if v.Azione != Nuovo && v.Azione != Aggiorna {
			continue
		}
		if stop.Load() {
			es.Interrotto = true
			break
		}
		_ = os.MkdirAll(filepath.Dir(v.Dst), 0o777)
		if v.Azione == Nuovo {
			// ricontrollo: se nel frattempo e' comparso, non si sovrascrive
			if _, e := os.Lstat(v.Dst); e == nil {
				log("SALTATO (comparso nel frattempo in destinazione): " + v.Rel)
				continue
			}
		}
		err := copiaFile(v, buf, stop, avanz)
		if err == errInterrotto {
			es.Interrotto = true
			log("Interrotto durante: " + v.Rel + " (il file in destinazione non e' stato toccato)")
			break
		}
		if err != nil {
			es.Errori++
			consecutivi++
			log(fmt.Sprintf("ERRORE %s: %v", v.Rel, err))
			if consecutivi >= 20 {
				log("Troppi errori consecutivi: supporto scollegato o pieno? Copia sospesa.")
				es.Interrotto = true
				break
			}
			continue
		}
		consecutivi = 0
		es.Bytes += v.Size
		if v.Azione == Nuovo {
			es.Copiati++
			log("Copiato:    " + v.Rel)
		} else {
			es.Aggiornati++
			log("Aggiornato: " + v.Rel)
		}
	}
	return es
}

func FormatBytes(b int64) string {
	const k = 1024.0
	f := float64(b)
	switch {
	case f >= k*k*k:
		return fmt.Sprintf("%.2f GB", f/(k*k*k))
	case f >= k*k:
		return fmt.Sprintf("%.1f MB", f/(k*k))
	case f >= k:
		return fmt.Sprintf("%.0f KB", f/k)
	}
	return fmt.Sprintf("%d byte", b)
}
