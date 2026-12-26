//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")
	comctl32 = syscall.NewLazyDLL("comctl32.dll")

	pRegisterClassEx     = user32.NewProc("RegisterClassExW")
	pCreateWindowEx      = user32.NewProc("CreateWindowExW")
	pDefWindowProc       = user32.NewProc("DefWindowProcW")
	pGetMessage          = user32.NewProc("GetMessageW")
	pTranslateMessage    = user32.NewProc("TranslateMessage")
	pDispatchMessage     = user32.NewProc("DispatchMessageW")
	pIsDialogMessage     = user32.NewProc("IsDialogMessageW")
	pPostQuitMessage     = user32.NewProc("PostQuitMessage")
	pPostMessage         = user32.NewProc("PostMessageW")
	pSendMessage         = user32.NewProc("SendMessageW")
	pShowWindow          = user32.NewProc("ShowWindow")
	pUpdateWindow        = user32.NewProc("UpdateWindow")
	pMoveWindow          = user32.NewProc("MoveWindow")
	pEnableWindow        = user32.NewProc("EnableWindow")
	pSetWindowText       = user32.NewProc("SetWindowTextW")
	pGetWindowText       = user32.NewProc("GetWindowTextW")
	pGetWindowTextLen    = user32.NewProc("GetWindowTextLengthW")
	pMessageBox          = user32.NewProc("MessageBoxW")
	pLoadCursor          = user32.NewProc("LoadCursorW")
	pLoadIcon            = user32.NewProc("LoadIconW")
	pSetTimer            = user32.NewProc("SetTimer")
	pGetDC               = user32.NewProc("GetDC")
	pReleaseDC           = user32.NewProc("ReleaseDC")
	pSetProcessDPIAware  = user32.NewProc("SetProcessDPIAware")
	pDestroyWindow       = user32.NewProc("DestroyWindow")
	pGetSysColorBrush    = user32.NewProc("GetSysColorBrush")
	pGetModuleHandle     = kernel32.NewProc("GetModuleHandleW")
	pGetDiskFreeSpaceEx  = kernel32.NewProc("GetDiskFreeSpaceExW")
	pCreateFont          = gdi32.NewProc("CreateFontW")
	pGetDeviceCaps       = gdi32.NewProc("GetDeviceCaps")
	pSHBrowseForFolder   = shell32.NewProc("SHBrowseForFolderW")
	pSHGetPathFromIDList = shell32.NewProc("SHGetPathFromIDListW")
	pShellExecute        = shell32.NewProc("ShellExecuteW")
	pCoInitializeEx      = ole32.NewProc("CoInitializeEx")
	pCoTaskMemFree       = ole32.NewProc("CoTaskMemFree")
	pInitCommonControls  = comctl32.NewProc("InitCommonControls")
	pCreateActCtx        = kernel32.NewProc("CreateActCtxW")
	pActivateActCtx      = kernel32.NewProc("ActivateActCtx")
)

type actCtx struct {
	cbSize                 uint32
	dwFlags                uint32
	lpSource               *uint16
	wProcessorArchitecture uint16
	wLangId                uint16
	lpAssemblyDirectory    *uint16
	lpResourceName         *uint16
	lpApplicationName      *uint16
	hModule                uintptr
}

const manifesto = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <dependency><dependentAssembly>
    <assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0"
      processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/>
  </dependentAssembly></dependency>
</assembly>`

// stileModerno attiva i controlli comuni v6 (aspetto Windows 10/11) senza risorse incorporate
func stileModerno() {
	f := filepath.Join(dirApp(), "CopiaSicura.manifest")
	if err := os.WriteFile(f, []byte(manifesto), 0o666); err != nil {
		return
	}
	ac := actCtx{lpSource: u16(f)}
	ac.cbSize = uint32(unsafe.Sizeof(ac))
	h, _, _ := pCreateActCtx.Call(uintptr(unsafe.Pointer(&ac)))
	if h != 0 && h != ^uintptr(0) {
		var cookie uintptr
		pActivateActCtx.Call(h, uintptr(unsafe.Pointer(&cookie)))
	}
}

const (
	wsOverlappedWindow = 0x00CF0000
	wsVisible          = 0x10000000
	wsChild            = 0x40000000
	wsTabstop          = 0x00010000
	wsVScroll          = 0x00200000
	wsExClientEdge     = 0x00000200
	esAutoHScroll      = 0x0080
	esMultiline        = 0x0004
	esReadOnly         = 0x0800
	esAutoVScroll      = 0x0040
	bsDefPushButton    = 0x0001
	wmCreate           = 0x0001
	wmDestroy          = 0x0002
	wmSize             = 0x0005
	wmClose            = 0x0010
	wmSetFont          = 0x0030
	wmGetMinMaxInfo    = 0x0024
	wmCommand          = 0x0111
	wmTimer            = 0x0113
	wmApp              = 0x8000
	emSetSel           = 0x00B1
	emReplaceSel       = 0x00C2
	emSetLimitText     = 0x00C5
	pbmSetPos          = 0x0402
	pbmSetRange32      = 0x0406
	cwUseDefault       = 0x80000000
	mbOK               = 0x0
	mbYesNo            = 0x4
	mbIconError        = 0x10
	mbIconQuestion     = 0x20
	mbIconWarning      = 0x30
	mbIconInfo         = 0x40
	idYes              = 6
	bifReturnOnlyFS    = 0x0001
	bifEditBox         = 0x0010
	bifNewDialogStyle  = 0x0040
	bffmInitialized    = 1
	bffmSetSelectionW  = 0x0400 + 103
)

const (
	idSrcEdit = 101 + iota
	idSrcBtn
	idDstEdit
	idDstBtn
	idAnalizza
	idCopia
	idStop
	idLog
	idApriLog
)

const (
	msgAnalisiFinita = wmApp + 1
	msgCopiaFinita   = wmApp + 2
)

type wndClassEx struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type msgT struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	ptX     int32
	ptY     int32
	private uint32
}

type browseInfo struct {
	hwndOwner      uintptr
	pidlRoot       uintptr
	pszDisplayName *uint16
	lpszTitle      *uint16
	ulFlags        uint32
	lpfn           uintptr
	lParam         uintptr
	iImage         int32
}

type minMaxInfo struct {
	reserved     [2]int32
	maxSize      [2]int32
	maxPosition  [2]int32
	minTrackSize [2]int32
	maxTrackSize [2]int32
}

// ---------------------------------------------------------------- stato

var (
	hInst, hMain, hFont                     uintptr
	hSrc, hDst, hBtnSrc, hBtnDst            uintptr
	hAnalizza, hCopia, hStop, hProg, hStato uintptr
	hLog, hApriLog                          uintptr
	hLblSrc, hLblDst, hLblLog               uintptr
	scala                                   = 1.0

	mu           sync.Mutex
	codaLog      []string
	testoStato   string
	byteFatti    atomic.Int64
	byteTotali   int64
	stop         atomic.Bool
	occupato     bool
	pianoCorr    *Piano
	erroreCorr   error
	soloAnalisi  bool
	esitoCorr    Esito
	inizioCopia  time.Time
	fileLog      *os.File
	copiaInCorso bool
	chiudiDopo   bool
)

func u16(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }
func px(v int) int         { return int(float64(v) * scala) }

func msgBox(testo, titolo string, flag uintptr) int {
	r, _, _ := pMessageBox.Call(hMain, uintptr(unsafe.Pointer(u16(testo))), uintptr(unsafe.Pointer(u16(titolo))), flag)
	return int(r)
}

func getText(h uintptr) string {
	n, _, _ := pGetWindowTextLen.Call(h)
	buf := make([]uint16, n+1)
	pGetWindowText.Call(h, uintptr(unsafe.Pointer(&buf[0])), n+1)
	return syscall.UTF16ToString(buf)
}

func setText(h uintptr, s string) {
	pSetWindowText.Call(h, uintptr(unsafe.Pointer(u16(s))))
}

func crea(ex uintptr, classe, testo string, stile uintptr, id int) uintptr {
	h, _, _ := pCreateWindowEx.Call(ex, uintptr(unsafe.Pointer(u16(classe))), uintptr(unsafe.Pointer(u16(testo))),
		stile|wsChild|wsVisible, 0, 0, 10, 10, hMain, uintptr(id), hInst, 0)
	pSendMessage.Call(h, wmSetFont, hFont, 1)
	return h
}

func muovi(h uintptr, x, y, w, hh int) {
	pMoveWindow.Call(h, uintptr(x), uintptr(y), uintptr(w), uintptr(hh), 1)
}

func abilita(h uintptr, on bool) {
	v := uintptr(0)
	if on {
		v = 1
	}
	pEnableWindow.Call(h, v)
}

func aggiungiLog(s string) {
	mu.Lock()
	codaLog = append(codaLog, s)
	if fileLog != nil {
		fmt.Fprintln(fileLog, s)
	}
	mu.Unlock()
}

func impostaStato(s string) {
	mu.Lock()
	testoStato = s
	mu.Unlock()
}

// ---------------------------------------------------------------- impostazioni

func dirApp() string {
	d, err := os.UserConfigDir()
	if err != nil {
		d = os.TempDir()
	}
	d = filepath.Join(d, "CopiaSicura")
	os.MkdirAll(d, 0o777)
	return d
}

func caricaImpostazioni() {
	b, err := os.ReadFile(filepath.Join(dirApp(), "cartelle.txt"))
	if err != nil {
		return
	}
	r := strings.Split(strings.ReplaceAll(string(b), "\r", ""), "\n")
	if len(r) > 0 {
		setText(hSrc, r[0])
	}
	if len(r) > 1 {
		setText(hDst, r[1])
	}
}

func salvaImpostazioni() {
	os.WriteFile(filepath.Join(dirApp(), "cartelle.txt"), []byte(getText(hSrc)+"\r\n"+getText(hDst)+"\r\n"), 0o666)
}

func apriFileLog(tipo string) {
	d := filepath.Join(dirApp(), "Log")
	os.MkdirAll(d, 0o777)
	nome := filepath.Join(d, time.Now().Format("2006-01-02_15-04-05")+"_"+tipo+".txt")
	f, err := os.Create(nome)
	if err == nil {
		f.Write([]byte{0xEF, 0xBB, 0xBF}) // UTF-8 per il Blocco note
		mu.Lock()
		fileLog = f
		mu.Unlock()
	}
}

func chiudiFileLog() {
	mu.Lock()
	if fileLog != nil {
		fileLog.Close()
		fileLog = nil
	}
	mu.Unlock()
}

func spazioLibero(path string) (int64, bool) {
	var libero, tot, totLib uint64
	r, _, _ := pGetDiskFreeSpaceEx.Call(uintptr(unsafe.Pointer(u16(path))),
		uintptr(unsafe.Pointer(&libero)), uintptr(unsafe.Pointer(&tot)), uintptr(unsafe.Pointer(&totLib)))
	return int64(libero), r != 0
}

// ---------------------------------------------------------------- selezione cartella

var browseCB = syscall.NewCallback(func(hwnd, msg, lp, data uintptr) uintptr {
	if msg == bffmInitialized && data != 0 {
		pSendMessage.Call(hwnd, bffmSetSelectionW, 1, data)
	}
	return 0
})

func scegliCartella(titolo, iniziale string) string {
	nomeBuf := make([]uint16, 260)
	var dati uintptr
	var ini *uint16
	if iniziale != "" {
		ini = u16(iniziale)
		dati = uintptr(unsafe.Pointer(ini))
	}
	bi := browseInfo{
		hwndOwner:      hMain,
		pszDisplayName: &nomeBuf[0],
		lpszTitle:      u16(titolo),
		ulFlags:        bifReturnOnlyFS | bifNewDialogStyle | bifEditBox,
		lpfn:           browseCB,
		lParam:         dati,
	}
	pidl, _, _ := pSHBrowseForFolder.Call(uintptr(unsafe.Pointer(&bi)))
	runtime.KeepAlive(ini)
	if pidl == 0 {
		return ""
	}
	defer pCoTaskMemFree.Call(pidl)
	buf := make([]uint16, 32768)
	r, _, _ := pSHGetPathFromIDList.Call(pidl, uintptr(unsafe.Pointer(&buf[0])))
	if r == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

// ---------------------------------------------------------------- operazioni

func setOccupato(on bool) {
	occupato = on
	abilita(hAnalizza, !on)
	abilita(hCopia, !on)
	abilita(hBtnSrc, !on)
	abilita(hBtnDst, !on)
	abilita(hSrc, !on)
	abilita(hDst, !on)
	abilita(hStop, on)
}

func avvia(analisi bool) {
	src := strings.TrimSpace(getText(hSrc))
	dst := strings.TrimSpace(getText(hDst))
	if err := ControllaCartelle(src, dst); err != nil {
		msgBox(err.Error(), "CopiaSicura", mbOK|mbIconWarning)
		return
	}
	salvaImpostazioni()
	soloAnalisi = analisi
	stop.Store(false)
	setText(hLog, "")
	pSendMessage.Call(hProg, pbmSetPos, 0, 0)
	setOccupato(true)
	if analisi {
		apriFileLog("analisi")
	} else {
		apriFileLog("copia")
	}
	aggiungiLog("Origine:      " + src)
	aggiungiLog("Destinazione: " + dst)
	aggiungiLog("Data:         " + time.Now().Format("02/01/2006 15:04:05"))
	aggiungiLog("")
	go func() {
		p, err := Analizza(src, dst, &stop, impostaStato)
		mu.Lock()
		pianoCorr, erroreCorr = p, err
		mu.Unlock()
		pPostMessage.Call(hMain, msgAnalisiFinita, 0, 0)
	}()
}

func riepilogoPiano(p *Piano) string {
	return fmt.Sprintf(
		"File nuovi da copiare:            %d  (%s)\r\n"+
			"File da aggiornare (piu' recenti): %d  (%s)\r\n"+
			"File gia' aggiornati:              %d\r\n"+
			"Piu' recenti in destinazione:      %d  (non toccati)\r\n"+
			"Dubbi (stessa data, dim. diversa): %d  (non toccati)\r\n"+
			"Conflitti nome file/cartella:      %d  (non toccati)\r\n"+
			"Cartelle da creare:                %d",
		p.NNuovi, FormatBytes(p.BytesNuovi), p.NAggiorna, FormatBytes(p.BytesAgg),
		p.NUguali, p.NDestRec, p.NDubbi, p.NConflitti, len(p.Cartelle))
}

func scriviDettagliPiano(p *Piano) {
	for _, a := range p.Avvisi {
		aggiungiLog("AVVISO: " + a)
	}
	for _, v := range p.Voci {
		switch v.Azione {
		case Nuovo:
			if soloAnalisi {
				aggiungiLog("Da copiare:    " + v.Rel)
			}
		case Aggiorna:
			if soloAnalisi {
				aggiungiLog("Da aggiornare: " + v.Rel)
			}
		case DestRecente:
			aggiungiLog("NON TOCCATO (piu' recente in destinazione): " + v.Rel)
		case Dubbio:
			aggiungiLog("NON TOCCATO (" + v.Nota + "): " + v.Rel)
		case Conflitto:
			aggiungiLog("CONFLITTO (" + v.Nota + "): " + v.Rel)
		}
	}
}

func analisiFinita() {
	mu.Lock()
	p, err := pianoCorr, erroreCorr
	mu.Unlock()
	if err != nil {
		aggiungiLog("Analisi non completata: " + err.Error())
		impostaStato("Analisi interrotta")
		chiudiFileLog()
		setOccupato(false)
		return
	}
	scriviDettagliPiano(p)
	aggiungiLog("")
	aggiungiLog(strings.ReplaceAll(riepilogoPiano(p), "\r\n", "\n"))
	if soloAnalisi {
		aggiungiLog("")
		aggiungiLog("SIMULAZIONE: nessun file e' stato copiato o modificato.")
		impostaStato("Simulazione completata - nessuna modifica eseguita")
		chiudiFileLog()
		setOccupato(false)
		return
	}
	if p.NNuovi+p.NAggiorna == 0 && len(p.Cartelle) == 0 {
		aggiungiLog("")
		aggiungiLog("Nulla da copiare: la destinazione e' gia' aggiornata.")
		impostaStato("Destinazione gia' aggiornata")
		chiudiFileLog()
		setOccupato(false)
		msgBox("La destinazione e' gia' aggiornata.\r\nNessun file da copiare.", "CopiaSicura", mbOK|mbIconInfo)
		return
	}
	testo := riepilogoPiano(p)
	if lib, ok := spazioLibero(p.Destinazione); ok {
		testo += "\r\n\r\nSpazio libero in destinazione: " + FormatBytes(lib)
		if p.SpazioNecessario() > lib {
			testo += "\r\n\r\nATTENZIONE: lo spazio libero potrebbe NON bastare (servono circa " + FormatBytes(p.SpazioNecessario()) + ")."
		}
	}
	testo += "\r\n\r\nNessun file verra' cancellato.\r\nProcedere con la copia?"
	if msgBox(testo, "CopiaSicura - Conferma", mbYesNo|mbIconQuestion) != idYes {
		aggiungiLog("")
		aggiungiLog("Copia annullata dall'utente: nessuna modifica eseguita.")
		impostaStato("Copia annullata")
		chiudiFileLog()
		setOccupato(false)
		return
	}
	aggiungiLog("")
	aggiungiLog("---- COPIA ----")
	byteFatti.Store(0)
	byteTotali = p.BytesDaScrivere()
	inizioCopia = time.Now()
	pSendMessage.Call(hProg, pbmSetRange32, 0, 1000)
	copiaInCorso = true
	go func() {
		es := Esegui(p, &stop, aggiungiLog, func(n int64) { byteFatti.Add(n) })
		mu.Lock()
		esitoCorr = es
		mu.Unlock()
		pPostMessage.Call(hMain, msgCopiaFinita, 0, 0)
	}()
}

func copiaFinita() {
	copiaInCorso = false
	mu.Lock()
	es := esitoCorr
	mu.Unlock()
	dur := time.Since(inizioCopia).Round(time.Second)
	r := fmt.Sprintf("File nuovi copiati: %d\r\nFile aggiornati: %d\r\nErrori: %d\r\nDati scritti: %s\r\nDurata: %s",
		es.Copiati, es.Aggiornati, es.Errori, FormatBytes(es.Bytes), dur)
	aggiungiLog("")
	if es.Interrotto {
		aggiungiLog("COPIA INTERROTTA")
	} else {
		aggiungiLog("COPIA COMPLETATA")
	}
	aggiungiLog(strings.ReplaceAll(r, "\r\n", "\n"))
	chiudiFileLog()
	if !es.Interrotto {
		pSendMessage.Call(hProg, pbmSetPos, 1000, 0)
	}
	setOccupato(false)
	if es.Interrotto {
		impostaStato("Copia interrotta")
		msgBox("Copia interrotta.\r\n\r\n"+r, "CopiaSicura", mbOK|mbIconWarning)
	} else if es.Errori > 0 {
		impostaStato("Copia completata con errori")
		msgBox("Copia completata con ERRORI (vedere il registro).\r\n\r\n"+r, "CopiaSicura", mbOK|mbIconWarning)
	} else {
		impostaStato("Copia completata")
		msgBox("Copia completata.\r\n\r\n"+r, "CopiaSicura", mbOK|mbIconInfo)
	}
}

func aggiornaGUI() {
	mu.Lock()
	righe := codaLog
	codaLog = nil
	st := testoStato
	testoStato = ""
	mu.Unlock()
	if len(righe) > 0 {
		t := strings.Join(righe, "\r\n") + "\r\n"
		t = strings.ReplaceAll(t, "\n", "\r\n")
		t = strings.ReplaceAll(t, "\r\r\n", "\r\n")
		pSendMessage.Call(hLog, emSetSel, ^uintptr(0)>>1, ^uintptr(0)>>1)
		pSendMessage.Call(hLog, emReplaceSel, 0, uintptr(unsafe.Pointer(u16(t))))
	}
	if copiaInCorso && byteTotali > 0 {
		f := byteFatti.Load()
		pos := f * 1000 / byteTotali
		pSendMessage.Call(hProg, pbmSetPos, uintptr(pos), 0)
		el := time.Since(inizioCopia).Seconds()
		vel := ""
		if el > 1 {
			vel = fmt.Sprintf(" - %s/s", FormatBytes(int64(float64(f)/el)))
		}
		st = fmt.Sprintf("Copia in corso: %s di %s (%d%%)%s", FormatBytes(f), FormatBytes(byteTotali), pos/10, vel)
	}
	if st != "" {
		setText(hStato, st)
	}
}

// ---------------------------------------------------------------- finestra

func layout(w, h int) {
	m := px(12)
	bw := px(110)
	rh := px(26)
	y := m
	muovi(hLblSrc, m, y, w-2*m, px(20))
	y += px(22)
	muovi(hSrc, m, y, w-3*m-bw, rh)
	muovi(hBtnSrc, w-m-bw, y, bw, rh)
	y += rh + px(12)
	muovi(hLblDst, m, y, w-2*m, px(20))
	y += px(22)
	muovi(hDst, m, y, w-3*m-bw, rh)
	muovi(hBtnDst, w-m-bw, y, bw, rh)
	y += rh + px(16)
	b1 := px(190)
	muovi(hAnalizza, m, y, b1, px(32))
	muovi(hCopia, m+b1+m, y, px(150), px(32))
	muovi(hStop, m+b1+m+px(150)+m, y, px(110), px(32))
	muovi(hApriLog, w-m-px(150), y, px(150), px(32))
	y += px(32) + px(14)
	muovi(hProg, m, y, w-2*m, px(20))
	y += px(24)
	muovi(hStato, m, y, w-2*m, px(20))
	y += px(26)
	muovi(hLblLog, m, y, w-2*m, px(20))
	y += px(22)
	lh := h - y - m
	if lh < px(50) {
		lh = px(50)
	}
	muovi(hLog, m, y, w-2*m, lh)
}

func wndProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case wmCreate:
		hMain = hwnd
		hLblSrc = crea(0, "STATIC", "Cartella di ORIGINE (viene solo letta, mai modificata):", 0, 0)
		hSrc = crea(wsExClientEdge, "EDIT", "", wsTabstop|esAutoHScroll, idSrcEdit)
		hBtnSrc = crea(0, "BUTTON", "Sfoglia...", wsTabstop, idSrcBtn)
		hLblDst = crea(0, "STATIC", "Cartella di DESTINAZIONE (riceve le copie, nessun file viene cancellato):", 0, 0)
		hDst = crea(wsExClientEdge, "EDIT", "", wsTabstop|esAutoHScroll, idDstEdit)
		hBtnDst = crea(0, "BUTTON", "Sfoglia...", wsTabstop, idDstBtn)
		hAnalizza = crea(0, "BUTTON", "Analizza (simulazione)", wsTabstop, idAnalizza)
		hCopia = crea(0, "BUTTON", "Avvia copia", wsTabstop|bsDefPushButton, idCopia)
		hStop = crea(0, "BUTTON", "Interrompi", wsTabstop, idStop)
		hApriLog = crea(0, "BUTTON", "Apri cartella log", wsTabstop, idApriLog)
		hProg = crea(0, "msctls_progress32", "", 0, 0)
		hStato = crea(0, "STATIC", "Pronto", 0, 0)
		hLblLog = crea(0, "STATIC", "Registro operazioni:", 0, 0)
		hLog = crea(wsExClientEdge, "EDIT", "", esMultiline|esReadOnly|esAutoVScroll|wsVScroll, idLog)
		pSendMessage.Call(hLog, emSetLimitText, 0x7FFFFFFE, 0)
		pSendMessage.Call(hProg, pbmSetRange32, 0, 1000)
		abilita(hStop, false)
		caricaImpostazioni()
		pSetTimer.Call(hwnd, 1, 150, 0)
		return 0
	case wmSize:
		layout(int(lp&0xFFFF), int((lp>>16)&0xFFFF))
		return 0
	case wmGetMinMaxInfo:
		mmi := (*minMaxInfo)(unsafe.Pointer(lp))
		mmi.minTrackSize = [2]int32{int32(px(640)), int32(px(460))}
		return 0
	case wmTimer:
		aggiornaGUI()
		return 0
	case msgAnalisiFinita:
		aggiornaGUI()
		if chiudiDopo {
			chiudiFileLog()
			pDestroyWindow.Call(hwnd)
			return 0
		}
		analisiFinita()
		return 0
	case msgCopiaFinita:
		aggiornaGUI()
		if chiudiDopo {
			chiudiFileLog()
			pDestroyWindow.Call(hwnd)
			return 0
		}
		copiaFinita()
		return 0
	case wmCommand:
		switch int(wp & 0xFFFF) {
		case idSrcBtn:
			if d := scegliCartella("Selezionare la cartella di ORIGINE", getText(hSrc)); d != "" {
				setText(hSrc, d)
			}
		case idDstBtn:
			if d := scegliCartella("Selezionare la cartella di DESTINAZIONE", getText(hDst)); d != "" {
				setText(hDst, d)
			}
		case idAnalizza:
			if !occupato {
				avvia(true)
			}
		case idCopia:
			if !occupato {
				avvia(false)
			}
		case idStop:
			stop.Store(true)
			impostaStato("Interruzione in corso...")
		case idApriLog:
			d := filepath.Join(dirApp(), "Log")
			os.MkdirAll(d, 0o777)
			pShellExecute.Call(hwnd, uintptr(unsafe.Pointer(u16("open"))), uintptr(unsafe.Pointer(u16(d))), 0, 0, 1)
		}
		return 0
	case wmClose:
		if occupato {
			if msgBox("Operazione in corso. Interrompere e chiudere?\r\n(Il file in copia in quel momento non viene lasciato a meta'.)", "CopiaSicura", mbYesNo|mbIconWarning) != idYes {
				return 0
			}
			// si attende la fine pulita dell'operazione, poi la finestra si chiude
			chiudiDopo = true
			stop.Store(true)
			impostaStato("Chiusura in corso...")
			salvaImpostazioni()
			return 0
		}
		salvaImpostazioni()
		pDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		pPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := pDefWindowProc.Call(hwnd, msg, wp, lp)
	return r
}

func main() {
	runtime.LockOSThread()
	stileModerno()
	pSetProcessDPIAware.Call()
	pCoInitializeEx.Call(0, 2)
	pInitCommonControls.Call()
	hInst, _, _ = pGetModuleHandle.Call(0)

	dc, _, _ := pGetDC.Call(0)
	dpi, _, _ := pGetDeviceCaps.Call(dc, 90) // LOGPIXELSY
	pReleaseDC.Call(0, dc)
	if dpi > 0 {
		scala = float64(dpi) / 96.0
	}
	hFont, _, _ = pCreateFont.Call(uintptr(int32(-px(15))), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0,
		uintptr(unsafe.Pointer(u16("Segoe UI"))))

	cursore, _, _ := pLoadCursor.Call(0, 32512)
	icona, _, _ := pLoadIcon.Call(0, 32512)
	sfondo, _, _ := pGetSysColorBrush.Call(15) // COLOR_BTNFACE
	classe := u16("CopiaSicuraWnd")
	wc := wndClassEx{
		lpfnWndProc:   syscall.NewCallback(wndProc),
		hInstance:     hInst,
		hIcon:         icona,
		hCursor:       cursore,
		hbrBackground: sfondo,
		lpszClassName: classe,
		hIconSm:       icona,
	}
	wc.cbSize = uint32(unsafe.Sizeof(wc))
	pRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc)))

	hwnd, _, _ := pCreateWindowEx.Call(0, uintptr(unsafe.Pointer(classe)),
		uintptr(unsafe.Pointer(u16("CopiaSicura - copia e aggiorna senza cancellare"))),
		wsOverlappedWindow|wsVisible, cwUseDefault, cwUseDefault, uintptr(px(820)), uintptr(px(620)), 0, 0, hInst, 0)
	pShowWindow.Call(hwnd, 5)
	pUpdateWindow.Call(hwnd)

	var m msgT
	for {
		r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		if d, _, _ := pIsDialogMessage.Call(hwnd, uintptr(unsafe.Pointer(&m))); d != 0 {
			continue
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}
