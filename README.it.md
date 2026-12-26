# CopiaSicura

*[English instructions](README.md)*

Un piccolo programma per Windows e Linux che copia una cartella in un'altra. Copia i file nuovi, aggiorna quelli più vecchi e **non cancella mai nulla**.

## Le regole che segue

- La cartella di origine viene solo letta, mai modificata.
- In destinazione non viene cancellato nulla.
- Un file esistente viene sostituito solo se quello di origine è più recente.
- I file più recenti in destinazione, o con la stessa data ma dimensione diversa, non vengono toccati e sono elencati nel registro.
- Ogni file passa da un file temporaneo: se la copia si interrompe, quello già presente resta intatto.

Ci sono anche la simulazione, il riepilogo con lo spazio libero prima della conferma, l'avanzamento con la velocità, il pulsante per interrompere e un registro per ogni operazione.

> CopiaSicura non conserva le versioni precedenti: quando un file viene aggiornato, la vecchia copia in destinazione viene sostituita. Non è un sistema di backup completo. Nessuna garanzia: prova prima la simulazione.

## Download

I file sono nella [pagina delle versioni](https://github.com/plotter-penguin/copiasicura/releases/latest).

| Sistema | File | Requisiti |
|---|---|---|
| Windows | `CopiaSicura.exe` | Windows 10 o 11 a 64 bit. Non si installa |
| Ubuntu, Debian | `copiasicura_1.0.0_all.deb` | Ubuntu 24.04 o successivo, Debian 13 o successivo |

**Windows:** il programma non ha una firma digitale, quindi SmartScreen può mostrare un avviso. Puoi confrontare il file con `SHA256SUMS.txt` oppure compilarlo da te.

**Ubuntu e Debian:** dalla cartella in cui hai scaricato il file:

```bash
sudo apt install ./copiasicura_1.0.0_all.deb
```

Per rimuoverlo: `sudo apt remove copiasicura`.

## Che cosa è stato provato

| Caso | Stato |
|---|---|
| Ubuntu 26.04: simulazione, copia, interruzione, chiusura durante la copia | Provato |
| Debian 13, Ubuntu 24.04 | Dovrebbe funzionare in base ai requisiti del pacchetto, **non provato** |
| Linux: dischi FAT, exFAT e NTFS | Previsti nel codice, **non provati su dischi reali** |

Le segnalazioni sono benvenute. I registri contengono nomi di cartelle e file: **togli i dati privati** prima di pubblicarli.

## Impostazioni e registri

- Windows: `%AppData%\CopiaSicura`
- Linux: `~/.config/CopiaSicura`

## Compilare dai sorgenti

**Windows** (Go 1.24 o successivo), in `windows/`:

```bash
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -H windowsgui" -o CopiaSicura.exe .
```

**Linux** (Python 3, GTK 4, libadwaita), in `linux/`:

```bash
python3 copiasicura.py            # avvio senza installare
python3 -m unittest test_motore   # prove automatiche
sh crea_deb.sh                    # crea il pacchetto .deb
```

## Licenza

[GPL v2](LICENSE)
