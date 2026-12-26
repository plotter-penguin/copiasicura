#!/usr/bin/python3
"""CopiaSicura - finestra dell'applicazione (GTK 4 / libadwaita)."""
import locale
import os
import sys
import threading
import time
from datetime import datetime

import gi

gi.require_version("Gtk", "4.0")
gi.require_version("Adw", "1")
from gi.repository import Adw, Gio, GLib, Gtk  # noqa: E402

import motore as m  # noqa: E402

APP_ID = "it.copiasicura.CopiaSicura"


def dir_app():
    d = os.path.join(GLib.get_user_config_dir(), "CopiaSicura")
    os.makedirs(d, exist_ok=True)
    return d


def dir_log():
    d = os.path.join(dir_app(), "Log")
    os.makedirs(d, exist_ok=True)
    return d


def pulito(s):
    """Nomi di file con caratteri non validi: resi visualizzabili."""
    return s.encode("utf-8", "surrogateescape").decode("utf-8", "replace").replace("\0", "")


def durata(sec):
    sec = round(sec)
    h, r = divmod(sec, 3600)
    mi, s = divmod(r, 60)
    if h:
        return f"{h}h{mi}m{s}s"
    return f"{mi}m{s}s" if mi else f"{s}s"


def riepilogo_piano(p):
    return (
        f"File nuovi da copiare: {p.n_nuovi}  ({m.format_bytes(p.bytes_nuovi)})\n"
        f"File da aggiornare (più recenti): {p.n_aggiorna}  ({m.format_bytes(p.bytes_agg)})\n"
        f"File già aggiornati: {p.n_uguali}\n"
        f"Più recenti in destinazione: {p.n_dest_rec}  (non toccati)\n"
        f"Dubbi (stessa data, dim. diversa): {p.n_dubbi}  (non toccati)\n"
        f"Conflitti nome file/cartella: {p.n_conflitti}  (non toccati)\n"
        f"Cartelle da creare: {len(p.cartelle)}"
    )


class Finestra(Adw.ApplicationWindow):
    def __init__(self, app):
        super().__init__(application=app, title="CopiaSicura - copia e aggiorna senza cancellare",
                         default_width=820, default_height=620)
        self.set_size_request(640, 460)
        self.set_icon_name(APP_ID)

        self.lock = threading.Lock()
        self.coda_log = []
        self.testo_stato = ""
        self.file_log = None
        self.stop = threading.Event()
        self.lavoro = None  # thread in esecuzione
        self.occupato = False
        self.solo_analisi = False
        self.copia_in_corso = False
        self.byte_fatti = 0
        self.byte_totali = 0
        self.inizio_copia = 0.0
        self.chiudi_dopo = False
        self.chiusura_chiesta = False

        self._costruisci()
        self._carica_impostazioni()
        self.connect("close-request", self._su_chiusura)
        GLib.timeout_add(150, self._aggiorna_gui)

    # ------------------------------------------------------------ finestra

    def _costruisci(self):
        box = Gtk.Box(orientation=Gtk.Orientation.VERTICAL, spacing=6,
                      margin_top=12, margin_bottom=12, margin_start=12, margin_end=12)

        def etichetta(testo):
            return Gtk.Label(label=testo, xalign=0, wrap=True)

        def riga_cartella(testo, titolo):
            et = etichetta(testo)
            campo = Gtk.Entry(hexpand=True, activates_default=True)
            et.set_mnemonic_widget(campo)
            btn = Gtk.Button(label="Sfoglia...")
            btn.connect("clicked", lambda *_: self._scegli_cartella(titolo, campo))
            riga = Gtk.Box(spacing=12, margin_bottom=8)
            riga.append(campo)
            riga.append(btn)
            box.append(et)
            box.append(riga)
            return campo, btn

        self.src, self.btn_src = riga_cartella(
            "Cartella di ORIGINE (viene solo letta, mai modificata):",
            "Selezionare la cartella di ORIGINE")
        self.dst, self.btn_dst = riga_cartella(
            "Cartella di DESTINAZIONE (riceve le copie, nessun file viene cancellato):",
            "Selezionare la cartella di DESTINAZIONE")

        riga = Gtk.Box(spacing=12, margin_bottom=8)
        self.btn_analizza = Gtk.Button(label="Analizza (simulazione)")
        self.btn_analizza.connect("clicked", lambda *_: self._avvia(True))
        self.btn_copia = Gtk.Button(label="Avvia copia", css_classes=["suggested-action"])
        self.btn_copia.connect("clicked", lambda *_: self._avvia(False))
        self.btn_stop = Gtk.Button(label="Interrompi", sensitive=False)
        self.btn_stop.connect("clicked", self._interrompi)
        btn_log = Gtk.Button(label="Apri cartella log", hexpand=True, halign=Gtk.Align.END)
        btn_log.connect("clicked", self._apri_cartella_log)
        for b in (self.btn_analizza, self.btn_copia, self.btn_stop, btn_log):
            riga.append(b)
        box.append(riga)

        self.barra = Gtk.ProgressBar()
        box.append(self.barra)
        self.stato = etichetta("Pronto")
        self.stato.set_margin_bottom(6)
        box.append(self.stato)

        box.append(etichetta("Registro operazioni:"))
        self.log = Gtk.TextView(editable=False, cursor_visible=False, monospace=True,
                                wrap_mode=Gtk.WrapMode.WORD_CHAR,
                                top_margin=6, bottom_margin=6, left_margin=8, right_margin=8)
        self.fine_log = self.log.get_buffer().create_mark(
            None, self.log.get_buffer().get_end_iter(), False)
        box.append(Gtk.ScrolledWindow(child=self.log, vexpand=True, has_frame=True))

        vista = Adw.ToolbarView(content=box)
        vista.add_top_bar(Adw.HeaderBar())
        self.set_content(vista)
        self.set_default_widget(self.btn_copia)

    def _messaggio(self, titolo, testo):
        d = Adw.AlertDialog(heading=titolo, body=pulito(testo))
        d.add_response("ok", "OK")
        d.set_default_response("ok")
        d.present(self)

    def _domanda(self, titolo, testo, si, risposta, distruttiva=False):
        d = Adw.AlertDialog(heading=titolo, body=pulito(testo))
        d.add_response("no", "No")
        d.add_response("si", si)
        d.set_close_response("no")
        if distruttiva:
            d.set_response_appearance("si", Adw.ResponseAppearance.DESTRUCTIVE)
            d.set_default_response("no")
        else:
            d.set_response_appearance("si", Adw.ResponseAppearance.SUGGESTED)
            d.set_default_response("si")
        d.connect("response", lambda _d, r: risposta(r == "si"))
        d.present(self)

    def _scegli_cartella(self, titolo, campo):
        dlg = Gtk.FileDialog(title=titolo, modal=True, accept_label="Seleziona")
        attuale = campo.get_text().strip()
        if os.path.isdir(attuale):
            dlg.set_initial_folder(Gio.File.new_for_path(attuale))

        def scelto(d, ris):
            try:
                f = d.select_folder_finish(ris)
            except GLib.Error:
                return  # annullato
            if f.get_path():
                campo.set_text(pulito(f.get_path()))
            else:
                self._messaggio("CopiaSicura", "Questa posizione non è utilizzabile come cartella.")

        dlg.select_folder(self, None, scelto)

    def _apri_cartella_log(self, *_):
        Gtk.FileLauncher(file=Gio.File.new_for_path(dir_log())).launch(self, None, None)

    # --------------------------------------------------- impostazioni e log

    def _carica_impostazioni(self):
        try:
            with open(os.path.join(dir_app(), "cartelle.txt"), encoding="utf-8") as f:
                r = f.read().split("\n")
        except (OSError, UnicodeDecodeError):
            return
        self.src.set_text(r[0])
        if len(r) > 1:
            self.dst.set_text(r[1])

    def _salva_impostazioni(self):
        try:
            with open(os.path.join(dir_app(), "cartelle.txt"), "w", encoding="utf-8") as f:
                f.write(f"{self.src.get_text()}\n{self.dst.get_text()}\n")
        except OSError:
            pass

    def _apri_file_log(self, tipo):
        nome = datetime.now().strftime("%Y-%m-%d_%H-%M-%S") + f"_{tipo}.txt"
        try:
            self.file_log = open(os.path.join(dir_log(), nome), "w", encoding="utf-8")
        except OSError:
            self.file_log = None

    def _chiudi_file_log(self):
        with self.lock:
            f, self.file_log = self.file_log, None
        if f:
            try:
                f.close()
            except OSError:
                pass

    def _scrivi(self, s):
        """Aggiunge una riga al registro (chiamabile da qualsiasi thread)."""
        s = pulito(s)
        with self.lock:
            self.coda_log.append(s)
            if self.file_log:
                try:
                    self.file_log.write(s + "\n")
                    self.file_log.flush()
                except OSError:
                    pass

    def _imposta_stato(self, s):
        with self.lock:
            self.testo_stato = s

    # ---------------------------------------------------------- operazioni

    def _set_occupato(self, on):
        self.occupato = on
        for w in (self.btn_analizza, self.btn_copia, self.btn_src, self.btn_dst, self.src, self.dst):
            w.set_sensitive(not on)
        self.btn_stop.set_sensitive(on)

    def _in_sottofondo(self, funzione, alla_fine):
        def corpo():
            try:
                ris, err = funzione(), None
            except Exception as e:  # riportato nel registro da alla_fine
                ris, err = None, e
            GLib.idle_add(finito, ris, err)

        def finito(ris, err):
            self.lavoro = None
            self._aggiorna_gui()
            if self.chiudi_dopo:
                self._chiudi_file_log()
                self.destroy()
            else:
                alla_fine(ris, err)
            return GLib.SOURCE_REMOVE

        self.lavoro = threading.Thread(target=corpo)
        self.lavoro.start()

    def _termina(self, stato):
        self._imposta_stato(stato)
        self._chiudi_file_log()
        self._set_occupato(False)

    def _avvia(self, analisi):
        if self.occupato:
            return
        src, dst = self.src.get_text().strip(), self.dst.get_text().strip()
        try:
            m.controlla_cartelle(src, dst)
        except (m.ErroreCartelle, OSError) as e:
            self._messaggio("CopiaSicura", str(e))
            return
        self._salva_impostazioni()
        self.solo_analisi = analisi
        self.stop.clear()
        self.log.get_buffer().set_text("")
        self.barra.set_fraction(0)
        self._set_occupato(True)
        self._apri_file_log("analisi" if analisi else "copia")
        self._scrivi("Origine:      " + src)
        self._scrivi("Destinazione: " + dst)
        self._scrivi("Data:         " + datetime.now().strftime("%d/%m/%Y %H:%M:%S"))
        self._scrivi("")
        self._in_sottofondo(lambda: m.analizza(src, dst, self.stop, self._imposta_stato),
                            self._analisi_finita)

    def _interrompi(self, *_):
        self.stop.set()
        self._imposta_stato("Interruzione in corso...")

    def _scrivi_dettagli(self, p):
        for a in p.avvisi:
            self._scrivi("AVVISO: " + a)
        for v in p.voci:
            if v.azione == m.NUOVO:
                if self.solo_analisi:
                    self._scrivi("Da copiare:    " + v.rel)
            elif v.azione == m.AGGIORNA:
                if self.solo_analisi:
                    self._scrivi("Da aggiornare: " + v.rel)
            elif v.azione == m.DEST_RECENTE:
                self._scrivi("NON TOCCATO (più recente in destinazione): " + v.rel)
            elif v.azione == m.DUBBIO:
                self._scrivi(f"NON TOCCATO ({v.nota}): {v.rel}")
            else:
                self._scrivi(f"CONFLITTO ({v.nota}): {v.rel}")

    def _analisi_finita(self, p, err):
        if err:
            self._scrivi("Analisi non completata: " + m.testo_errore(err))
            self._termina("Analisi interrotta")
            return
        self._scrivi_dettagli(p)
        self._scrivi("")
        self._scrivi(riepilogo_piano(p))
        if self.solo_analisi:
            self._scrivi("")
            self._scrivi("SIMULAZIONE: nessun file è stato copiato o modificato.")
            self._termina("Simulazione completata - nessuna modifica eseguita")
            return
        if p.n_nuovi + p.n_aggiorna == 0 and not p.cartelle:
            self._scrivi("")
            self._scrivi("Nulla da copiare: la destinazione è già aggiornata.")
            self._termina("Destinazione già aggiornata")
            self._messaggio("CopiaSicura", "La destinazione è già aggiornata.\nNessun file da copiare.")
            return
        testo = riepilogo_piano(p)
        try:
            st = os.statvfs(p.destinazione)
            libero = st.f_bavail * st.f_frsize
        except OSError:
            pass
        else:
            testo += "\n\nSpazio libero in destinazione: " + m.format_bytes(libero)
            if p.spazio_necessario() > libero:
                testo += ("\n\nATTENZIONE: lo spazio libero potrebbe NON bastare (servono circa "
                          + m.format_bytes(p.spazio_necessario()) + ").")
        testo += "\n\nNessun file verrà cancellato.\nProcedere con la copia?"
        self._domanda("CopiaSicura - Conferma", testo, "Sì, copia",
                      lambda si: self._conferma_copia(p, si))

    def _conferma_copia(self, p, si):
        if not si:
            self._scrivi("")
            self._scrivi("Copia annullata dall'utente: nessuna modifica eseguita.")
            self._termina("Copia annullata")
            return
        self._scrivi("")
        self._scrivi("---- COPIA ----")
        self.byte_fatti = 0
        self.byte_totali = p.bytes_da_scrivere()
        self.inizio_copia = time.monotonic()
        self.copia_in_corso = True

        def avanz(n):
            self.byte_fatti += n  # scritto da un solo thread

        self._in_sottofondo(lambda: m.esegui(p, self.stop, self._scrivi, avanz), self._copia_finita)

    def _copia_finita(self, es, err):
        self.copia_in_corso = False
        if err:
            self._scrivi("")
            self._scrivi("COPIA INTERROTTA: " + m.testo_errore(err))
            self._termina("Copia interrotta")
            self._messaggio("Copia interrotta", m.testo_errore(err))
            return
        r = (f"File nuovi copiati: {es.copiati}\nFile aggiornati: {es.aggiornati}\n"
             f"Errori: {es.errori}\nDati scritti: {m.format_bytes(es.bytes)}\n"
             f"Durata: {durata(time.monotonic() - self.inizio_copia)}")
        self._scrivi("")
        self._scrivi("COPIA INTERROTTA" if es.interrotto else "COPIA COMPLETATA")
        self._scrivi(r)
        if not es.interrotto:
            self.barra.set_fraction(1)
        if es.interrotto:
            self._termina("Copia interrotta")
            self._messaggio("Copia interrotta", r)
        elif es.errori:
            self._termina("Copia completata con errori")
            self._messaggio("Copia completata con ERRORI", "Vedere il registro.\n\n" + r)
        else:
            self._termina("Copia completata")
            self._messaggio("Copia completata", r)

    def _aggiorna_gui(self):
        with self.lock:
            righe, self.coda_log = self.coda_log, []
            st, self.testo_stato = self.testo_stato, ""
        if righe:
            b = self.log.get_buffer()
            b.insert(b.get_end_iter(), "\n".join(righe) + "\n")
            self.log.scroll_mark_onscreen(self.fine_log)
        if self.copia_in_corso and self.byte_totali > 0:
            f = self.byte_fatti
            fraz = min(1.0, f / self.byte_totali)
            self.barra.set_fraction(fraz)
            el = time.monotonic() - self.inizio_copia
            vel = f" - {m.format_bytes(int(f / el))}/s" if el > 1 else ""
            if not self.stop.is_set():
                st = (f"Copia in corso: {m.format_bytes(f)} di {m.format_bytes(self.byte_totali)} "
                      f"({int(fraz * 100)}%){vel}")
        if st:
            self.stato.set_text(st)
        return GLib.SOURCE_CONTINUE

    # ------------------------------------------------------------ chiusura

    def _su_chiusura(self, *_):
        if not self.occupato:
            self._salva_impostazioni()
            return False
        if self.chiudi_dopo or self.chiusura_chiesta:
            return True
        self.chiusura_chiesta = True
        self._domanda("Operazione in corso",
                      "Interrompere e chiudere?\n"
                      "(Il file in copia in quel momento non viene lasciato a metà.)",
                      "Interrompi e chiudi", self._conferma_chiusura, distruttiva=True)
        return True

    def _conferma_chiusura(self, si):
        self.chiusura_chiesta = False
        if not si:
            return
        self._salva_impostazioni()
        if self.lavoro is None:
            self._chiudi_file_log()
            self.destroy()
            return
        # si attende la fine pulita dell'operazione, poi la finestra si chiude
        self.chiudi_dopo = True
        self.stop.set()
        self._imposta_stato("Chiusura in corso...")


class App(Adw.Application):
    def __init__(self):
        super().__init__(application_id=APP_ID)

    def do_activate(self):
        w = self.props.active_window or Finestra(self)
        w.present()


def main():
    try:
        locale.setlocale(locale.LC_ALL, "")
    except locale.Error:
        pass
    GLib.set_application_name("CopiaSicura")
    return App().run(sys.argv)


if __name__ == "__main__":
    sys.exit(main())
