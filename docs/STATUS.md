# Status verifikasi RelayDesk 0.1

Diperbarui 2026-11-08. Ini belum rilis produksi atau bukti seluruh OS/agent asli
sudah lolos acceptance. Pengguna menetapkan Ubuntu 22 (baseline 22.04) dan memilih
menguji Windows 11 VPS sendiri. [Panduan manual](MANUAL_ACCEPTANCE.md) memuat setup,
langkah uji, hasil yang diharapkan, installer/signing dan pelaporan tanpa credential.

## Fitur desktop aktif yang sekarang diimplementasikan

| Area | Implementasi | Batas bukti |
| --- | --- | --- |
| GNOME Wayland | Helper embedded Python GI/GTK3, RemoteDesktop + ScreenCast portal, PipeWire/GStreamer, Notify* kompatibel baseline GNOME 42 | Uji Gio/fake portal dan GStreamer sumber uji; belum consent/input GNOME asli |
| Capture/input | Satu monitor yang dipilih user, PNG, dimensi/scale/session/frame metadata, koordinat pixel/logical, Unicode keysym/chord, cancel, revoke/lock signal | Mixed DPI, hotplug, aplikasi GNOME dan clipboard/IME nyata masih acceptance manual |
| Kontrol lokal | Window GTK/WinForms, awal Pause, Resume eksplisit, Stop/offline Stop, indikator agent/perangkat dan kelas aktivitas | GTK nyata diuji di Xvfb; WinForms/hotkey/hook belum dijalankan di Windows |
| Pause dan lease | Cancel context shell/file/GUI, epoch lokal membuang job lama dan lease; Resume perlu acquire baru | Efek yang sudah terjadi tidak di-undo; full-shell bukan sandbox |
| Stop/autostart | Marker privat disimpan sebelum penghentian; autostart menghormati Stop; pairing dipertahankan | Login/autostart desktop asli masih manual |
| Shortcut/takeover | GNOME custom shortcut eksplisit + Unix IPC privat, shortcut window; Windows Ctrl+Alt+P dan low-level physical-input hooks + session notifications | Takeover otomatis GNOME tidak tersedia; Windows injection flags/driver harus diuji |
| Frame guard | Screenshot baru sebelum tiap input pada connector interaktif, umur 30 detik, sekali pakai, terikat agent, lease dan generasi | `--headless` adalah mode tes tanpa guard/window, ditolak pada Wayland |
| Doctor | Teks/JSON schema 1, timeout, config regular/bounded, endpoint auth read-only, status dependency/consent, tanpa raw URL/token/error | Tidak melakukan capture/input; unknown/needs_consent bukan bukti GUI gagal atau siap |
| Installer Windows | Source Inno Setup per-user, build/sign script, validasi signature saat sertifikat diberikan | Belum dibangun/dipasang di Windows; sertifikat belum tersedia, tidak ada klaim signed artifact |

Tidak menambah model/AI pada PC, tidak mengubah dua agent, WireGuard/CHR atau
kredensial produksi. Pairing pertama masih wizard console, kemudian window kontrol
lokal. Gateway tetap Go standard library; helper runtime desktop memakai paket OS.

## Pengujian yang dijalankan untuk perubahan ini

- `gofmt`, `go vet`, `go test -race ./... -count=1`, termasuk Xvfb/Tk. Regresi
  mencakup Pause/Resume/Stop, pembatalan job/lease dan no replay, frame invalidation,
  endpoint doctor tanpa side effect, redaksi error dan config bounded.
- Build Linux amd64, Windows amd64 (cross-compile), DEB, pengecekan identitas/legal
  notices dan checksum. Build Windows bukan bukti PowerShell/GUI/installer berjalan.
- GTK window nyata pada Xvfb: tombol Resume, screenshot melalui MCP dengan frame
  metadata, satu input berhasil, reuse frame ditolak; Pause CLI membunuh shell,
  gateway tersinkron, Stop saat gateway mati, config tetap ada dan autostart
  menghormati marker Stop.
- Tes portal melalui Gio D-Bus pada session bus privat dengan service portal
  tiruan: response accept/deny/cancel dan request handle. Ini bukan consent GNOME.
- GStreamer nyata dengan `videotestsrc`, PNG encoder dan appsink; fake input bus
  memeriksa scaling 2x, bounds, Unicode keysyms, urutan chord/release serta cancel.
  Ini bukan frame dari PipeWire desktop atau injeksi ke compositor asli.
- SDK MCP Python resmi 1.30.0/jsonschema 4.26.0: HTTP dan stdio, 15 schema tool,
  discovery/lease/file/exec/release dan izin. Target localhost, bukan dua agent asli.
- Browser Chromium: dashboard drawer desktop/390/320 px, auth/permission/revoke,
  XSS literal, focus trap, Escape/backdrop, draft, pending mutation dan secret cleanup.
- Dpkg install/remove di root sementara dengan dependency dilewati; apt install/
  remove lengkap di **container Ubuntu 22.04** dengan dependency GTK/GStreamer/
  PipeWire dan pengecekan element runtime. Container tidak menjalankan GNOME login.

- Docker build/runtime gateway lulus: non-root/read-only, Compose policy, auth,
  pairing, hashed state, restart, revoke dan SIGTERM dengan job pending; legal
  notices terbaca oleh user runtime.
- `govulncheck` 1.9.0 (Go 1.27.3), source Linux dan target Windows: tidak ada
  kerentanan yang dilaporkan. Ini tidak memindai semua paket OS/Python/GTK/GStreamer.

Tes lokal menemukan dan memperbaiki dua race/perilaku: hasil shell yang dibatalkan
semula belum `isError`; dan Stop dapat keluar sebelum marker tersimpan/ACK IPC
terkirim. Tes black-box diulang hingga lulus. Detail tambahan di test-results.txt.

## Perbaikan hasil review 2026-11-12

Tidak ada di paket `v0.1.0-preview.1`; masuk mulai `v0.1.0-preview.2`.

- Lease: aksi sebelumnya memotong lease 5 menit menjadi timeout aksi + 1 menit
  (default 2 menit). Sekarang tiap aksi memperbarui lease ke 5 menit dan tidak
  pernah memendekkannya. Tes regresi Go.
- X11 `desktop_key`: nama tombol di-lowercase sehingga `f5`, `insert` dll.
  diabaikan xdotool tetapi dilaporkan sukses. Sekarang F1–F24/Insert/Print dll.
  dipetakan ke keysym X11 dan nama tak dikenal menjadi error. Diuji Xvfb + Tk.
- Marker Stop: sebelumnya ikut tertulis saat display hilang (logout/X server
  mati) dan saat SIGTERM/Ctrl+C dengan gateway lambat, sehingga autostart
  berikutnya menolak jalan. Sekarang hanya Stop lokal eksplisit (tombol, tutup
  window, `control --op stop`) yang menulis marker; connector tetap berhenti saat
  window hilang. Diuji GTK nyata di Xvfb, bukan logout GNOME asli.
- Kode pairing kedaluwarsa sekarang dibersihkan dari state saat kode baru dibuat.
- Windows, **hanya cross-compile, belum dijalankan di Windows**: `browser_open`
  yang gagal kini menjadi error; penutupan window karena logoff/shutdown tidak
  lagi dikirim sebagai Stop. Masukkan ke acceptance manual Windows.

Tambahan pada tanggal yang sama (juga mulai `v0.1.0-preview.2`):

- Gateway: limiter autentikasi gagal 30/menit per alamat IP (HTTP 429, tercatat
  di audit), perbandingan admin token constant-time, rotasi audit 8 MiB dengan
  satu generasi lama, dan `http://[::1]` diterima sebagai loopback. Tes Go.
- Wizard tanpa argumen menunggu Enter setelah error bila stdin terminal, supaya
  pesan terbaca di console hasil double-click. Diuji pada pty Linux; console
  Windows belum dijalankan.
- `packaging/relaydesk-gateway.service`: contoh unit systemd, ikut di DEB tetapi
  tidak diaktifkan. Lolos `systemd-analyze verify`; belum dijalankan di host
  systemd asli.
- Workflow Pylint diganti CI Go (gofmt, vet Linux/Windows, test race, build).
  Belum pernah berjalan di GitHub: Actions masih terblokir billing.

## Menu terminal connector (2026-12-11)

Masuk mulai `v0.1.0-preview.3`. `relaydesk connector --terminal` mengganti window
kontrol dengan menu teks (r Resume, p Pause, s Status, q Stop, h Help) pada
terminal yang sama. Mulai Pause, Resume hanya dari stdin terminal lokal, frame
guard tetap aktif, `system_info.local_control` bernilai `terminal`. Stop menulis
marker; EOF/terminal tertutup berhenti tanpa marker. Ditolak pada GNOME Wayland,
tanpa TTY, atau bersama `--headless`/`--autostart`. Di Windows mode ini tidak
memiliki shortcut Ctrl+Alt+P, hook takeover maupun session guard WinForms.

Tes Go (gateway nyata via httptest): agent ditolak sebelum Resume, acquire
setelah `r`, input tanpa screenshot ditolak, `p` memblokir, `q` menulis marker,
input tertutup berhenti tanpa marker. Smoke test binary Linux di pty nyata
dengan gateway lokal. **Console Windows belum dijalankan.**

## Menu terminal lanjutan (2026-12-11)

Menu menerima `r [durasi]` (auto-pause), `k` (kick lewat generasi lokal baru),
`l` (20 aksi terakhir tanpa argumen/output), serta `persist on|off` dan
`root on|off` yang berlaku saat itu juga dan disimpan ke config. Mengubah sesi
permanen memutus lease yang ada; `root on` dicek dengan `sudo -n`. `relaydesk
start` adalah alias `connector` dan memakai mode tersimpan; tanpa TTY ia membuka
window. Tes Go untuk kick/log/auto-pause/toggle/simpan (juga sebagai user
non-root tanpa sudo), dan uji binary di pty dengan gateway lokal + panggilan MCP.

## Review race (2026-12-11)

`go test -race` 8x berulang bersih. Diperbaiki: `r` saat sudah berjalan dulu
mengganti generasi sehingga membatalkan aksi agent dan memutus lease (sekarang
hanya mengubah timer; tes regresi); timer auto-pause kini diserialkan dengan
perintah menu agar tidak membatalkan perintah yang baru diketik; cancel root tidak
lagi mengirim SIGKILL tertunda ke grup PID yang mungkin sudah dipakai ulang (cancel
child root tetap diuji sebagai user non-root dengan sudo nyata).

Lanjutan: helper Wayland menolak Resume yang sudah usang karena Pause sebelum atau
selama permintaan consent (tes Gio + fake portal); wizard menyimpan pilihan hanya
setelah connector memegang lock, jadi instance kedua tidak menimpa setelan yang
sedang berjalan (tes Go + pty); pesan pause/stop/execute/cancel ke helper menunggu
ruang antrean hingga 2 detik alih-alih dianggap helper mati saat antrean status
penuh (tes Go). Consent GNOME asli belum diuji.

## Review race lanjutan (2026-12-12)

`root off` di menu terminal kini memulai generasi baru (seperti `persist`), jadi
`system_exec_root` yang sedang berjalan dibatalkan dan agent harus acquire lagi;
`root on` tidak membatalkan apa pun. Pause/Stop dari `relaydesk control` tidak
lagi menghapus timer auto-pause yang dipasang operator lewat `r 30m` setelah
Pause itu: `Notify` hanya menghapus timer bila sesi masih paused. Keduanya punya
tes regresi; `go test -race -count=2 ./...`, `go vet` dan `packaging/build.sh`
bersih.

Pause/Stop dari `relaydesk control` tidak lagi bisa terbuang saat jendela atau
menu sibuk: antrean `external` (4 slot, dibuang saat penuh) diganti
`localNotices` yang menyimpan notice terakhir tanpa memblok, dan Stop tidak
tertimpa Pause sesudahnya (tes Go). Helper Wayland memegang lock selama satu
job, jadi Pause lalu Resume cepat tidak lagi menutup pipeline/fd/sesi portal di
bawah job yang masih berjalan; tombol/tuts yang ditekan dilepas di sesi lama
dulu. Tes `integration/test_portal_backend.py` (TeardownTest) hanya dijalankan
dengan stub `gi` karena di sini tidak ada typelib Gtk/Gst; **belum diuji di
GNOME Wayland asli, portal, PipeWire maupun GStreamer.**

## Struktur paket (2026-12-12)

`internal/core` yang dulu satu paket besar sekarang dipecah, tanpa ubah perilaku:
`internal/protocol` (tipe wire, versi MCP, `Secret`, batas pesan),
`internal/securefile` (tulis file privat atomik + sync direktori, open regular
file), `internal/hostexec` (shell, root via `sudo -n`, sudoers, file, browser,
backend desktop), `internal/client` (HTTP client, file credential, bridge MCP),
`internal/connector` (loop connector, sesi lokal, frame guard, window/menu,
wizard, doctor, helper `native/`), `internal/gateway` (auth, izin, lease,
dispatch, MCP, admin, dashboard `web/`) dan `internal/testutil` (helper tes).
Gateway tidak meng-import connector/hostexec; CI sekarang ngecek itu. Kode
dipindah apa adanya, cuma identifier yang perlu lintas paket yang di-export.
Jumlah tes Go tetap 76, semuanya ikut pindah ke paket kodenya. Ada `Makefile`
(`make check`, `make build`). `gofmt`, `go vet` Linux/Windows,
`go test -race -count=1 ./...` dan `packaging/build.sh` bersih. Tes X11 sekarang
`RELAYDESK_X11_TEST=1 go test -race ./internal/hostexec -run '^TestLinux'`;
belum dijalankan ulang di sini (tanpa Xvfb), begitu juga GUI/Wayland/Windows.

## Takeover dan Wayland di menu terminal (2026-12-22)

Menu terminal Linux kini Pause otomatis pada input fisik: pembaca evdev di Go
(tombol/klik/scroll, gerak pointer >=30 unit per detik; release/autorepeat dan
jitter diabaikan), dengan rescan hotplug, jeda 2 detik setelah Resume, toggle
`takeover on|off` tersimpan (`takeover_off`); watcher baru dijalankan saat takeover on. Tanpa akses `/dev/input` ia memakai
`sudo -n relaydesk input-watch` yang hanya mencetak baris kosong; tanpa keduanya
menu menulis alasannya. `doctor` melaporkan status takeover. Windows terminal
belum punya takeover.

GNOME Wayland tidak lagi ditolak di menu terminal: helper Python `--portal`
(tanpa GTK window) menerima Resume hanya dari Go setelah operator mengetik `r`;
gate di Go me-resume sesi hanya untuk consent yang masih berlaku, consent telat
setelah Pause dibuang dan helper diminta berhenti. `consent on|off`
(`remember_consent`) memakai `persist_mode`=2 + `restore_token` RemoteDesktop v2;
token disimpan 0600 di samping config. Wizard menawarkan menu terminal juga di
Wayland.

Diuji: tes Go evdev dengan FIFO (tekan, release, autorepeat, jitter, gerak, roda),
takeover di menu (grace, off, watcher hanya jalan saat on), gate consent (consent telat, exit
helper bukan Stop); tes Python helper headless dengan portal palsu dan opsi
D-Bus `persist_mode`/`restore_token` lewat bus palsu; binary di pty sebagai user
non-root dengan sudo nyata dan `/dev/input/event0` FIFO root-only (agent ditolak
setelah satu tombol, proses root berhenti saat `q`); menu Wayland di pty dengan
session bus tanpa portal (tetap Pause, alasan tampil); tes GTK window Xvfb tetap
lulus. **Belum diuji:** keyboard/mouse fisik asli, GNOME Wayland asli (dialog,
restore token, input), SSH ke sesi Wayland.

## Takeover di menu terminal Windows (2026-12-22)

Menu terminal Windows kini memasang hook `WH_KEYBOARD_LL`/`WH_MOUSE_LL` di Go
(thread OS terkunci + message loop sendiri, dilepas saat connector berhenti),
seperti window WinForms. Tombol/klik/roda fisik langsung Pause; input bertanda
injected (agent) diabaikan; gerak mouse harus berkelanjutan (>=3 event, >=30
px dalam 1 detik), jadi satu lompatan `SetCursorPos` dari `desktop_move` tidak
Pause. Aturan gerak yang sama kini dipakai Linux. Tes klasifikasi pesan hook dan
deteksi gerak berjalan di Linux; build/vet Windows amd64/386/arm64 bersih.
**Belum dijalankan di Windows asli** (hook, flag injected, RDP, console).
README bagian menu terminal ditulis ulang sebagai panduan operator.

## Uji ujung ke ujung mode CLI (2026-12-22)

`integration/test_terminal_computer_use.py` menjalankan binary dist dengan
`connector --terminal` di pty, gateway lokal dan Xvfb dengan window Tk asli:
agent ditolak sebelum `r`; screenshot PNG 900x650 dengan frame_id; klik, ketik
Unicode dan Ctrl+L diterima window Tk; input tanpa screenshot baru ditolak; aksi
agent tidak memicu takeover; satu tombol fisik tiruan (FIFO lewat
`RELAYDESK_INPUT_DIR`, hanya untuk tes, dibuang oleh sudo) mem-Pause dan
menolak agent sampai `r`; setelah `r` agent bisa acquire dan screenshot lagi.
Lulus 4x berturut-turut di sini, juga tes X11 hostexec dan semua tes Go.
**Belum diuji:** keyboard/mouse asli, GNOME Wayland asli, Windows asli.

## Installer 1 baris (2026-12-11)

`packaging/install.sh` (Linux) dan `packaging/install.ps1` (Windows) mengunduh
release, memverifikasi `SHA256SUMS`, memasang, pairing lalu membuka menu terminal.
Dashboard menampilkan perintahnya pada hasil pairing. Diuji di container sebagai
user non-root dengan mirror lokal dari `dist/`: pairing + menu terminal di pty,
checksum rusak ditolak, release preview.2 asli ditolak karena belum punya menu
terminal. Jalur DEB/apt tidak dijalankan di sini. `install.ps1` hanya diparse dan
logika checksum-nya dicoba di PowerShell 7 Linux; **belum dijalankan di Windows**.
Masuk mulai `v0.1.0-preview.3`; sejak itu script diambil dari aset release, bukan `main`.

## Wizard, sesi permanen dan root (2026-12-11)

Masuk mulai `v0.1.0-preview.3`. Wizard menanyakan window/menu terminal, sesi
permanen dan akses root, lalu menyimpannya di config (Enter memakai ulang, `c`
mengubah). Sesi permanen: connector mengirim `persistent`, gateway memberi lease
yang hanya berakhir lewat release, Pause/Stop/generasi lokal baru, izin/revoke
atau restart gateway. Root: tool MCP baru `system_exec_root` (16 tool), dijalankan
lewat `sudo -n` dengan wrapper yang membunuh grup proses saat SIGTERM; butuh
opt-in operator dan izin tool agent. `relaydesk sudoers` memasang/menghapus aturan
NOPASSWD yang divalidasi `visudo`.

Tes Go: pilihan wizard/default/Wayland/setup sudo, lease permanen tidak dipendekkan
aksi dan hilang saat Pause, `system_exec_root` menolak tanpa opt-in, aturan sudoers
(mode 0440, nama user divalidasi, disable). Sebagai user non-root dengan aturan
sudoers nyata di container: `id -u` = 0 dan cancellation membunuh child root;
tanpa aturan tes dilewati. Wizard end-to-end dijalankan di pty Linux. **Belum diuji
di Ubuntu desktop asli maupun console Windows.**

## Publikasi paket

`v0.1.0-preview.3` sudah disiapkan dan diuji dari mirror lokal, tetapi belum terbit
per 22 Desember 2026; perintah 1 baris baru berfungsi setelah release itu terbit.

[Prerelease v0.1.0-preview.2](https://github.com/firefuck/connector-for-agent/releases/tag/v0.1.0-preview.2)
diterbitkan pemilik pada 12 November 2026 lewat upload manual; Actions masih
terblokir billing. Paket dibangun dari `e7ab765b2bfc3cff5480cf086a7bf0680e297233`
dengan Go 1.24.7; tag menunjuk merge commit `902b2cd` dengan tree yang sama.
Kesepuluh aset diunduh ulang tanpa token dan SHA-256 cocok dengan build: EXE
portable, ZIP Windows, DEB, binary Linux, legal notices, quickstart, build info
dan checksum. EXE unsigned. Saat pemeriksaan terakhir release masih memuat tiga
file tambahan di luar rencana: `preview2-assets.zip` (bundel seluruh aset, hash
cocok dengan build), `env` (salinan `SHA256SUMS`) dan `release-notes.md`.
Rilis sebelumnya:

[Prerelease v0.1.0-preview.1](https://github.com/firefuck/connector-for-agent/releases/tag/v0.1.0-preview.1)
sudah diterbitkan pada 8 November 2026 dengan 10 aset: EXE portable, ZIP Windows,
DEB, binary Linux, legal notices, quickstart, build info dan checksum. Source
paket: `f054c36af62e1e7d42d561c90d793d07688cffe7`. Semua aset diunduh ulang dan
SHA-256 cocok. Link publik EXE/DEB/ZIP/checksum juga diperiksa tanpa token.
Publikasi langsung berhasil; Actions masih terblokir billing. EXE unsigned.
Lihat [catatan publikasi](RELEASE_PUBLISHING.md).

## Yang belum dapat dinyatakan selesai

- Acceptance GNOME Ubuntu 22.04 asli: consent accept/deny/revoke, lock/unlock,
  monitor/scaling/hotplug, Unicode/IME, browser dan VS Code. Host asli belum diakses.
- Windows 11/10/Server: WinForms, physical takeover versus injected input,
  shortcut/session notification, DPI/multimonitor, UAC manual, installer/uninstall
  dan signing. Pengguna menjalankan uji manual; tidak ada sertifikat publisher di sini.
- Agent VPS dan Hermes asli belum dihubungkan. SDK lokal tidak menggantikan uji host.
- Takeover otomatis GNOME tidak disediakan portal; fallback Pause/shortcut tersedia.
  Tidak ada libei backend, portal persistence/restore token atau multi-stream sharing.
- Kontrol lock/login/UAC secure desktop dan RDP disconnected tetap di luar target
  desktop aktif. Tidak ada privileged service broker atau auto-login.
- mTLS/device keypair, short-lived auth/OAuth, passkey/2FA, DPAPI/keychain,
  WebSocket/video/PTY/output streaming, chunked transfer, DOM/CDP, drag,
  monitor enumeration, failover, rate limit per-identitas, durable jobs dan
  upgrade orchestration tetap backlog lanjutan.

## Fitur dan audit sebelumnya yang dipertahankan

Dashboard cream/terracotta dengan slide drawer. Bearer hashed, ACL device/tool,
exclusive leases, bounded bodies/file tools, CSP, private atomic config, redaksi,
cancellation HTTP/MCP/stdio dan shutdown, tanpa replay. Linux X11 memakai utility
OS; Windows user-session PowerShell/.NET; tidak otomatis mengangkat privilege.

Refactor models/auth/http/admin/connector/dispatch dan limits tetap dipakai.
Identitas produk di identity.go; LICENSE proprietary, NOTICE, third-party notices,
`relaydesk license`, pemeriksaan branding dan checksum. Repo tetap public; editor
source bisa mengubah pemeriksaan/branding. Lisensi membatasi izin hukum, bukan
anti-copy absolut. Checksum unsigned tidak membuktikan publisher.

Audit/scan Go pada 2026-11-07 sebelumnya tidak menemukan kerentanan terlapor;
lihat SECURITY_REVIEW.md dan test-results.txt untuk versi/tool/batas. Jangan
menganggap hasil historis sebagai scan CVE terbaru semua package OS/GTK/GStreamer.
