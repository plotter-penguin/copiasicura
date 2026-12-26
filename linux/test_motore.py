"""Prove del motore: python3 -m unittest -v test_motore"""
import errno
import os
import tempfile
import threading
import time
import unittest
from unittest import mock

import motore as m

S = m.SEC


def w(p, testo, t):
    os.makedirs(os.path.dirname(p), exist_ok=True)
    with open(p, "w") as f:
        f.write(testo)
    os.utime(p, ns=(t, t))


def r(p):
    with open(p) as f:
        return f.read()


def foto(d):
    return sorted((p, os.lstat(p).st_mtime_ns, os.lstat(p).st_mode, os.lstat(p).st_size)
                  for b, ds, fs in os.walk(d) for p in [b] + [os.path.join(b, f) for f in fs])


class Prove(unittest.TestCase):
    def setUp(self):
        t = tempfile.TemporaryDirectory()
        self.addCleanup(t.cleanup)
        self.base = t.name
        self.src, self.dst = t.name + "/src", t.name + "/dst"
        os.mkdir(self.src)
        os.mkdir(self.dst)
        self.ora = int(time.time()) * S
        self.vecchio = self.ora - 48 * 3600 * S
        self.stop = threading.Event()
        self.log = []

    def analizza(self):
        return m.analizza(self.src, self.dst, self.stop)

    def esegui(self, p, avanz=lambda n: None):
        return m.esegui(p, self.stop, self.log.append, avanz)

    def temporanei(self):
        return [f for _, _, fs in os.walk(self.dst) for f in fs if f.endswith(m.TMP_SUFFIX)]

    def test_copia(self):
        """Stesso scenario della prova della versione Windows."""
        s, d, ora, old = self.src, self.dst, self.ora, self.vecchio
        w(s + "/nuovo.txt", "N", ora)
        w(s + "/sub/a/prof.txt", "P", ora)
        os.mkdir(s + "/vuota")
        w(s + "/agg.txt", "NUOVA", ora)
        w(d + "/agg.txt", "vecchia", old)
        w(s + "/rec.txt", "orig", old)
        w(d + "/rec.txt", "dest piu recente", ora)
        w(s + "/ug.txt", "x", ora)
        w(d + "/ug.txt", "x", ora + S)
        w(s + "/dub.txt", "abc", ora)
        w(d + "/dub.txt", "abcdef", ora)
        w(s + "/legale.txt", "z", ora)
        w(d + "/legale.txt", "z", ora - 3600 * S)
        w(d + "/solo_dest.txt", "resta", old)
        os.symlink(s + "/nuovo.txt", s + "/link")
        m.controlla_cartelle(s, d)
        prima = foto(s)
        p = self.analizza()
        self.assertEqual((p.n_nuovi, p.n_aggiorna, p.n_uguali, p.n_dest_rec, p.n_dubbi), (2, 1, 2, 1, 1))
        self.assertEqual(len(p.avvisi), 1)
        es = self.esegui(p)
        self.assertEqual((es.errori, es.copiati, es.aggiornati, es.interrotto), (0, 2, 1, False))
        self.assertEqual(r(d + "/agg.txt"), "NUOVA")
        self.assertEqual(r(d + "/rec.txt"), "dest piu recente")
        self.assertEqual(r(d + "/dub.txt"), "abcdef")
        self.assertEqual(r(d + "/solo_dest.txt"), "resta")
        self.assertEqual(r(d + "/sub/a/prof.txt"), "P")
        self.assertTrue(os.path.isdir(d + "/vuota"))
        self.assertEqual(os.stat(d + "/agg.txt").st_mtime_ns, ora)
        self.assertEqual(foto(s), prima, "ORIGINE MODIFICATA")
        p2 = self.analizza()
        self.assertEqual((p2.n_nuovi, p2.n_aggiorna, p2.cartelle), (0, 0, []))
        self.assertEqual(self.temporanei(), [])

    def test_cartelle_non_valide(self):
        os.mkdir(self.src + "/sub")
        os.symlink(self.src + "/sub", self.base + "/scorciatoia")
        for a, b in [(self.src, self.src + "/sub"), (self.src + "/sub", self.src), (self.src, self.src),
                     (self.src, self.base + "/scorciatoia"), ("", self.dst), (self.src, "/non/esiste")]:
            with self.assertRaises(m.ErroreCartelle, msg=(a, b)):
                m.controlla_cartelle(a, b)
        # su Linux "src" e "SRC" sono cartelle diverse
        os.mkdir(self.base + "/SRC")
        m.controlla_cartelle(self.src, self.base + "/SRC")

    def test_conflitti_e_cartelle_sistema(self):
        w(self.src + "/x", "file", self.ora)
        os.mkdir(self.dst + "/x")
        w(self.src + "/y/f", "f", self.ora)
        w(self.dst + "/y", "sono un file", self.vecchio)
        w(self.src + "/l", "nuovo", self.ora)
        w(self.base + "/fuori", "fuori", self.vecchio)
        os.symlink(self.base + "/fuori", self.dst + "/l")
        for c in ("$RECYCLE.BIN", ".Trash-1000", "lost+found"):
            w(f"{self.src}/{c}/f", "f", self.ora)
        p = self.analizza()
        self.assertEqual((p.n_conflitti, p.n_nuovi, p.cartelle), (3, 0, []))
        self.esegui(p)
        self.assertEqual(r(self.dst + "/y"), "sono un file")
        self.assertEqual(r(self.base + "/fuori"), "fuori")
        self.assertTrue(os.path.islink(self.dst + "/l"))

    def test_interruzione(self):
        w(self.src + "/grande", "a" * (3 << 20), self.ora)
        w(self.dst + "/grande", "vecchio", self.vecchio)
        es = self.esegui(self.analizza(), lambda n: self.stop.set())
        self.assertTrue(es.interrotto)
        self.assertEqual(r(self.dst + "/grande"), "vecchio")
        self.assertEqual(self.temporanei(), [])
        with self.assertRaises(m.Interrotto):
            self.analizza()

    def test_cambiato_nel_frattempo(self):
        w(self.src + "/a", "A", self.ora)
        w(self.src + "/b", "B", self.vecchio)
        w(self.dst + "/b", "bb", self.vecchio - 999 * S)
        p = self.analizza()
        w(self.dst + "/a", "comparso", self.vecchio)
        w(self.dst + "/b", "piu recente", self.ora)
        es = self.esegui(p)
        self.assertEqual((es.copiati, es.aggiornati, es.errori), (0, 0, 1))
        self.assertEqual((r(self.dst + "/a"), r(self.dst + "/b")), ("comparso", "piu recente"))
        self.assertEqual(self.temporanei(), [])

    def test_disco_scollegato(self):
        w(self.src + "/a", "A", self.ora)
        p = self.analizza()
        os.rmdir(self.dst)
        es = self.esegui(p)
        self.assertTrue(es.interrotto)
        self.assertFalse(os.path.exists(self.dst))
        p.disco_dest = -1  # altro disco nello stesso percorso
        os.mkdir(self.dst)
        self.assertTrue(self.esegui(p).interrotto)
        self.assertEqual(os.listdir(self.dst), [])

    def test_errori_consecutivi(self):
        for i in range(40):
            w(f"{self.src}/f{i:02}", "x", self.ora)
        p = self.analizza()
        with mock.patch.object(m, "_copia_file", side_effect=OSError(errno.EIO, "I/O")):
            es = self.esegui(p)
        self.assertEqual((es.errori, es.interrotto), (20, True))
        with mock.patch.object(m, "_copia_file", side_effect=OSError(errno.EINVAL, "nome")):
            es = self.esegui(p)
        self.assertEqual((es.errori, es.interrotto), (40, False))

    def test_permessi_e_nomi(self):
        w(self.src + "/script.sh", "#!/bin/sh", self.ora)
        os.chmod(self.src + "/script.sh", 0o755)
        w(self.src + "/privato", "p", self.ora)
        os.chmod(self.src + "/privato", 0o600)
        lungo = "è" * 125 + ".txt"  # 254 byte
        w(f"{self.src}/{lungo}", "lungo", self.ora)
        with open(os.fsencode(self.src) + b"/non\xffutf8", "w") as f:
            f.write("x")
        es = self.esegui(self.analizza())
        self.assertEqual((es.copiati, es.errori), (4, 0), self.log)
        self.assertEqual(os.stat(self.dst + "/script.sh").st_mode & 0o777, 0o755 & ~m._umask)
        self.assertEqual(os.stat(self.dst + "/privato").st_mode & 0o777, 0o600)
        self.assertEqual(r(f"{self.dst}/{lungo}"), "lungo")

    def test_illeggibile(self):
        if os.geteuid() == 0:
            self.skipTest("root")
        w(self.src + "/chiusa/f", "f", self.ora)
        w(self.src + "/z", "z", self.ora)
        os.chmod(self.src + "/chiusa", 0)
        self.addCleanup(os.chmod, self.src + "/chiusa", 0o700)
        p = self.analizza()
        self.assertEqual((len(p.avvisi), p.n_nuovi), (1, 1))

    def test_spazio_e_formati(self):
        p = m.Piano("", "", bytes_nuovi=10, bytes_agg=5, bytes_sostituiti=8, max_agg=5)
        self.assertEqual((p.spazio_necessario(), p.bytes_da_scrivere()), (12, 15))
        self.assertEqual([m.format_bytes(x) for x in (5, 2048, 1572864, 3 << 30)],
                         ["5 byte", "2 KB", "1.5 MB", "3.00 GB"])


if __name__ == "__main__":
    unittest.main()
