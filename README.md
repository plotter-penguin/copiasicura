# CopiaSicura

*[Istruzioni in italiano](README.it.md)*

A small one-way folder copy tool for Windows and Linux. It copies new files, updates older ones and **never deletes anything**. The interface is in Italian.

## Rules it follows

- The source folder is only read, never changed.
- Nothing is ever deleted from the destination.
- An existing file is replaced only if the source file is newer.
- Files that are newer in the destination, or have the same date but a different size, are left alone and listed in the log.
- Each file is written to a temporary file first, so an interrupted copy leaves the existing file intact.

There is also a simulation mode, a summary with free space before you confirm, progress and speed, a stop button and a log for every run.

> CopiaSicura does not keep old versions: when a file is updated, the previous copy in the destination is replaced. It is not a full backup system. There is no warranty: try the simulation first.

## Download

Get the files from the [Releases page](https://github.com/plotter-penguin/copiasicura/releases/latest).

| System | File | Requirements |
|---|---|---|
| Windows | `CopiaSicura.exe` | Windows 10 or 11, 64-bit. No installation |
| Ubuntu, Debian | `copiasicura_1.0.0_all.deb` | Ubuntu 24.04 or later, Debian 13 or later |

**Windows:** the program is not digitally signed, so SmartScreen may show a warning. You can check the file against `SHA256SUMS.txt`, or build it yourself.

**Ubuntu and Debian:** from the folder with the downloaded file:

```bash
sudo apt install ./copiasicura_1.0.0_all.deb
```

To remove it: `sudo apt remove copiasicura`.

## What has been tested

| Case | Status |
|---|---|
| Ubuntu 26.04: simulation, copy, stop, closing during a copy | Tested |
| Debian 13, Ubuntu 24.04 | Expected to work from the package requirements, **not tested** |
| Linux: FAT, exFAT and NTFS drives | Handled in the code, **not tested on real drives** |

Reports are welcome. Logs contain folder and file names: **remove anything private** before posting them.

## Settings and logs

- Windows: `%AppData%\CopiaSicura`
- Linux: `~/.config/CopiaSicura`

## Build from source

**Windows** (Go 1.24 or later), in `windows/`:

```bash
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -H windowsgui" -o CopiaSicura.exe .
```

**Linux** (Python 3, GTK 4, libadwaita), in `linux/`:

```bash
python3 copiasicura.py            # run without installing
python3 -m unittest test_motore   # run the tests
sh crea_deb.sh                    # build the .deb
```

## License

[GPL v2](LICENSE)
