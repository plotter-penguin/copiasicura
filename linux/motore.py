"""CopiaSicura - motore di copia unidirezionale (versione Ubuntu).

Regole: l'origine viene SOLO letta; in destinazione nessun file viene mai
cancellato; un file esistente viene sostituito solo se quello in origine
è più recente.
"""
import errno
import hashlib
import os
import stat
from dataclasses import dataclass, field

TMP_SUFFIX = ".copiasicura_tmp"
SEC = 1_000_000_000
# tolleranza sulle date: FAT32 (chiavette USB) memorizza i secondi a passi di 2
TOLLERANZA = 2 * SEC
ORA = 3600 * SEC
BLOCCO = 1 << 20
MAX_ERRORI_CONSECUTIVI = 20

NUOVO = "nuovo"                # non esiste in destinazione -> copia
AGGIORNA = "aggiorna"          # origine più recente -> sovrascrive
UGUALE = "uguale"              # stessa data -> nulla
DEST_RECENTE = "dest_recente"  # destinazione più recente -> non toccato
DUBBIO = "dubbio"              # stessa data, dimensione diversa -> non toccato
CONFLITTO = "conflitto"        # file/cartella con lo stesso nome -> non toccato

CARTELLE_SISTEMA = {
    # Windows (dischi e chiavette condivisi)
    "system volume information", "$recycle.bin", "recycler", "$recycled",
    # Linux
    "lost+found", ".trash",
}

_umask = os.umask(0o022)
os.umask(_umask)


class ErroreCartelle(Exception):
    pass


class Interrotto(Exception):
    pass


@dataclass
class Voce:
    rel: str
    src: str
    dst: str
    size: int
    mtime_ns: int
    mode: int
    azione: str = NUOVO
    dst_size: int = 0
    nota: str = ""


@dataclass
class Piano:
    origine: str
    destinazione: str
    disco_dest: int = 0
    voci: list = field(default_factory=list)
    cartelle: list = field(default_factory=list)  # (relativa, permessi)
    avvisi: list = field(default_factory=list)
    n_nuovi: int = 0
    n_aggiorna: int = 0
    n_uguali: int = 0
    n_dest_rec: int = 0
    n_dubbi: int = 0
    n_conflitti: int = 0
    bytes_nuovi: int = 0
    bytes_agg: int = 0
    bytes_sostituiti: int = 0
    max_agg: int = 0

    def bytes_da_scrivere(self):
        return self.bytes_nuovi + self.bytes_agg

    def spazio_necessario(self):
        """Nuovi + differenza degli aggiornati + il file temporaneo più grande."""
        return max(0, self.bytes_nuovi + self.bytes_agg
                   - self.bytes_sostituiti + self.max_agg)


@dataclass
class Esito:
    copiati: int = 0
    aggiornati: int = 0
    errori: int = 0
    bytes: int = 0
    interrotto: bool = False


def format_bytes(b):
    k = 1024.0
    if b >= k ** 3:
        return f"{b / k ** 3:.2f} GB"
    if b >= k ** 2:
        return f"{b / k ** 2:.1f} MB"
    if b >= k:
        return f"{b / k:.0f} KB"
    return f"{b} byte"


def testo_errore(e):
    if isinstance(e, OSError) and e.strerror:
        return e.strerror
    return str(e)


def _cartella_sistema(nome):
    n = nome.lower()
    return n in CARTELLE_SISTEMA or n.startswith(".trash-")


def _dentro(figlio, padre):
    """True se figlio è padre o sta dentro padre.

    Confronta le cartelle vere, non i nomi: funziona anche con i collegamenti
    e con i dischi che non distinguono maiuscole e minuscole.
    """
    rif = os.stat(padre)
    p = os.path.realpath(figlio)
    while True:
        try:
            if os.path.samestat(os.stat(p), rif):
                return True
        except OSError:
            pass
        su = os.path.dirname(p)
        if su == p:
            return False
        p = su


def controlla_cartelle(src, dst):
    """Verifica che le due cartelle siano utilizzabili."""
    src, dst = src.strip(), dst.strip()
    if not src or not dst:
        raise ErroreCartelle("Selezionare sia la cartella di origine che quella di destinazione.")
    if not os.path.isdir(src):
        raise ErroreCartelle(f"La cartella di origine non esiste o non è raggiungibile:\n{src}")
    if not os.path.isdir(dst):
        raise ErroreCartelle(f"La cartella di destinazione non esiste o non è raggiungibile:\n{dst}")
    if os.path.samefile(src, dst):
        raise ErroreCartelle("Origine e destinazione sono la stessa cartella.")
    if _dentro(dst, src):
        raise ErroreCartelle("La destinazione si trova DENTRO l'origine: non è consentito\n"
                             "(i file verrebbero ricopiati all'infinito).")
    if _dentro(src, dst):
        raise ErroreCartelle("L'origine si trova DENTRO la destinazione: non è consentito.")


def _stessa_ora_con_legale(diff, s1, s2):
    """Le chiavette FAT salvano l'ora locale: dopo il cambio ora legale/solare
    un file identico può risultare spostato di 1 ora."""
    return s1 == s2 and ORA - TOLLERANZA <= abs(diff) <= ORA + TOLLERANZA


def _elenca(cartella):
    with os.scandir(cartella) as it:
        return sorted(it, key=lambda e: os.fsencode(e.name))


def analizza(src, dst, stop=None, stato=None):
    """Confronta origine e destinazione senza modificare nulla."""
    src = os.path.abspath(src.strip())
    dst = os.path.abspath(dst.strip())
    p = Piano(src, dst, disco_dest=os.stat(dst).st_dev)
    conta = 0

    def illeggibile(rel, e):
        p.avvisi.append(f"Non leggibile, saltato: {rel} ({testo_errore(e)})")

    try:
        pila = [iter(_elenca(src))]
    except OSError as e:
        illeggibile(".", e)
        pila = []

    while pila:
        if stop is not None and stop.is_set():
            raise Interrotto("operazione interrotta dall'utente")
        d = next(pila[-1], None)
        if d is None:
            pila.pop()
            continue
        rel = os.path.relpath(d.path, src)
        dp = os.path.join(dst, rel)
        try:
            e_cartella = d.is_dir(follow_symlinks=False)
            e_file = d.is_file(follow_symlinks=False)
            info = d.stat(follow_symlinks=False)
        except OSError as e:
            illeggibile(rel, e)
            continue

        if e_cartella:
            if _cartella_sistema(d.name):
                continue
            try:
                if not stat.S_ISDIR(os.lstat(dp).st_mode):
                    p.n_conflitti += 1
                    p.avvisi.append("CONFLITTO: in destinazione esiste un FILE o un collegamento "
                                    f"con il nome della cartella {rel} - cartella saltata")
                    continue
            except OSError:
                p.cartelle.append((rel, info.st_mode))
            try:
                pila.append(iter(_elenca(d.path)))
            except OSError as e:
                illeggibile(rel, e)
            continue

        if not e_file:
            p.avvisi.append("Collegamento/elemento speciale non copiato: " + rel)
            continue
        if d.name.lower().endswith(TMP_SUFFIX):
            continue

        v = Voce(rel, d.path, dp, info.st_size, info.st_mtime_ns, info.st_mode)
        try:
            di = os.lstat(dp)
        except FileNotFoundError:
            v.azione = NUOVO
        except OSError as e:
            v.azione, v.nota = CONFLITTO, testo_errore(e)
        else:
            v.dst_size = di.st_size
            diff = info.st_mtime_ns - di.st_mtime_ns
            if stat.S_ISDIR(di.st_mode):
                v.azione = CONFLITTO
                v.nota = "in destinazione esiste una CARTELLA con lo stesso nome"
            elif not stat.S_ISREG(di.st_mode):
                v.azione = CONFLITTO
                v.nota = "in destinazione esiste un collegamento con lo stesso nome"
            elif _stessa_ora_con_legale(diff, info.st_size, di.st_size):
                v.azione = UGUALE
            elif diff > TOLLERANZA:
                v.azione = AGGIORNA
            elif diff < -TOLLERANZA:
                v.azione = DEST_RECENTE
            elif info.st_size != di.st_size:
                v.azione = DUBBIO
                v.nota = ("stessa data ma dimensione diversa "
                          f"(origine {format_bytes(info.st_size)}, destinazione {format_bytes(di.st_size)})")
            else:
                v.azione = UGUALE

        if v.azione == NUOVO:
            p.n_nuovi += 1
            p.bytes_nuovi += v.size
        elif v.azione == AGGIORNA:
            p.n_aggiorna += 1
            p.bytes_agg += v.size
            p.bytes_sostituiti += v.dst_size
            p.max_agg = max(p.max_agg, v.size)
        elif v.azione == UGUALE:
            p.n_uguali += 1
        elif v.azione == DEST_RECENTE:
            p.n_dest_rec += 1
        elif v.azione == DUBBIO:
            p.n_dubbi += 1
        else:
            p.n_conflitti += 1
        if v.azione != UGUALE:
            p.voci.append(v)

        conta += 1
        if stato and conta % 200 == 0:
            stato(f"Analisi in corso... {conta} file esaminati")
    if stato:
        stato(f"Analisi completata: {conta} file esaminati")
    return p


def _nome_temporaneo(dst):
    cart, nome = os.path.split(dst)
    if len(os.fsencode(nome)) + len(TMP_SUFFIX) > 255:  # limite di Linux sui nomi
        nome = hashlib.sha1(os.fsencode(nome)).hexdigest()
    return os.path.join(cart, nome + TMP_SUFFIX)


def _scrivi_tutto(fd, dati):
    while dati:
        dati = dati[os.write(fd, dati):]


def _copia_file(v, buf, stop, avanz):
    """Copia passando per un file temporaneo: se la copia si interrompe
    (chiavetta scollegata, ecc.) il file già presente resta intatto."""
    tmp = _nome_temporaneo(v.dst)
    fin = os.open(v.src, os.O_RDONLY | os.O_CLOEXEC)  # sola lettura
    try:
        fout = os.open(tmp, os.O_CREAT | os.O_TRUNC | os.O_WRONLY | os.O_CLOEXEC | os.O_NOFOLLOW, 0o600)
        try:
            try:
                while True:
                    if stop.is_set():
                        raise Interrotto
                    n = os.readv(fin, [buf])
                    if n == 0:
                        break
                    _scrivi_tutto(fout, memoryview(buf)[:n])
                    avanz(n)
                try:
                    os.fchmod(fout, v.mode & 0o777 & ~_umask)
                except OSError:
                    pass  # FAT/exFAT non hanno i permessi
                os.fsync(fout)
            finally:
                os.close(fout)
            try:
                os.utime(tmp, ns=(v.mtime_ns, v.mtime_ns))  # mantiene la data originale
            except OSError:
                pass
            # Controllo di sicurezza: se nel frattempo la destinazione è cambiata non la si tocca
            try:
                di = os.lstat(v.dst)
            except FileNotFoundError:
                pass
            else:
                if v.azione == NUOVO:
                    raise OSError("nel frattempo il file è comparso in destinazione - non sovrascritto")
                if di.st_mtime_ns - v.mtime_ns > TOLLERANZA:
                    raise OSError("nel frattempo il file in destinazione è diventato più recente - non sovrascritto")
            os.rename(tmp, v.dst)
        except BaseException:
            try:
                os.remove(tmp)  # rimuove solo il proprio file temporaneo
            except OSError:
                pass
            raise
    finally:
        os.close(fin)


def _disco_presente(p):
    """Su Linux, staccato un disco, il suo percorso può restare come cartella
    vuota del disco interno: si verifica che sia ancora lo stesso disco."""
    try:
        return os.stat(p.destinazione).st_dev == p.disco_dest
    except OSError:
        return False


def esegui(p, stop, log, avanz):
    """Applica il piano. log riceve i messaggi, avanz i byte scritti."""
    es = Esito()

    def scollegato():
        es.errori += 1
        es.interrotto = True
        log("ERRORE: la destinazione non è più raggiungibile (supporto scollegato?). Copia sospesa.")

    for rel, mode in p.cartelle:
        if stop.is_set():
            es.interrotto = True
            return es
        if not _disco_presente(p):
            scollegato()
            return es
        c = os.path.join(p.destinazione, rel)
        try:
            os.makedirs(c, exist_ok=True)
        except OSError as e:
            es.errori += 1
            log(f"ERRORE creazione cartella {rel}: {testo_errore(e)}")
            continue
        try:
            os.chmod(c, (mode & 0o777 & ~_umask) | 0o700)
        except OSError:
            pass

    buf = bytearray(BLOCCO)
    consecutivi = 0
    for v in p.voci:
        if v.azione not in (NUOVO, AGGIORNA):
            continue
        if stop.is_set():
            es.interrotto = True
            break
        if not _disco_presente(p):
            scollegato()
            break
        # ricontrollo: se nel frattempo è comparso, non si sovrascrive
        if v.azione == NUOVO and os.path.lexists(v.dst):
            log("SALTATO (comparso nel frattempo in destinazione): " + v.rel)
            continue
        try:
            os.makedirs(os.path.dirname(v.dst), exist_ok=True)
            _copia_file(v, buf, stop, avanz)
        except Interrotto:
            es.interrotto = True
            log(f"Interrotto durante: {v.rel} (il file in destinazione non è stato toccato)")
            break
        except OSError as e:
            es.errori += 1
            if e.errno == errno.EINVAL:
                # nome valido su Linux ma non su FAT/exFAT/NTFS: il disco funziona
                log(f"ERRORE {v.rel}: nome non ammesso sul disco di destinazione "
                    '(caratteri come : ? * " < > |)')
                continue
            consecutivi += 1
            log(f"ERRORE {v.rel}: {testo_errore(e)}")
            if consecutivi >= MAX_ERRORI_CONSECUTIVI:
                log("Troppi errori consecutivi: supporto scollegato o pieno? Copia sospesa.")
                es.interrotto = True
                break
            continue
        consecutivi = 0
        es.bytes += v.size
        if v.azione == NUOVO:
            es.copiati += 1
            log("Copiato:    " + v.rel)
        else:
            es.aggiornati += 1
            log("Aggiornato: " + v.rel)
    return es
