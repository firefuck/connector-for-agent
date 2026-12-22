# Handoff RelayDesk — 2026-11-08

Baca AGENTS.md, README.md, STATUS.md dan MANUAL_ACCEPTANCE.md. Jangan gunakan
Context.dev. Pertahankan dua agent (VPS dan Hermes), gateway homelab serta
WireGuard/CHR. Tidak ada deployment/credential produksi di workspace.

## Keputusan pengguna

- Target desktop aktif ketika user bekerja: Ubuntu 22 (baseline 22.04/GNOME 42),
  Windows 11 VPS, serta nantinya Windows 10/Server.
- RDP disconnected/terkunci dan UAC otomatis bukan prioritas. Jangan mematikan
  UAC/lock atau memasang auto-login.
- Pengguna memilih menguji Windows secara manual; dokumentasi harus lengkap.
  Tidak perlu meminta lagi akses VPS untuk pekerjaan ini.
- Lisensi proprietary/branding tertanam sudah dipush pada f6432f0. Repo tetap
  public; tidak ada anti-copy absolut. Jangan memasukkan secret ke binary.
- Dashboard tetap cream/terracotta dengan slide drawer per menu, bukan semua
  form di halaman ringkasan. Connector baru mempunyai window kontrol lokal;
  pairing awal tetap wizard console.

## Implementasi lanjutan

Catatan 2026-12-12: file connector di bawah ini sekarang ada di `internal/connector/`
(termasuk `native/`), gateway di `internal/gateway/`, eksekusi host di
`internal/hostexec/`. Lihat tabel struktur di README dan STATUS.md.

`connector.go` menjalankan loop dengan LocalSession/generasi lokal. Pause/Resume
mengganti generation, membatalkan context kerja dan menginvalidasi job/lease pada
gateway. `Device.Paused` mencegah acquire/dispatch. `/connector-state` melakukan
sinkronisasi; `/diagnose` hanya autentikasi read-only tanpa dequeue/heartbeat.
Stop menyimpan marker sebelum menghentikan loop supaya autostart tidak balapan
menyalakan connector lagi. Tidak ada Resume lewat MCP atau Unix control API.

`interactive.go` menghubungkan window helper melalui private stdin/stdout pipes,
Unix control Linux (0700 dir/0600 socket + flock) atau file lock Windows. Normal
connector mulai Pause. `--headless` khusus tes X11/shell dan ditolak pada Wayland.
`--autostart` menghormati marker Stop; start manual menghapus marker.

`native/linux.py` embedded: GTK3, RemoteDesktop + ScreenCast portal, PipeWire lewat
GStreamer, Notify* untuk baseline GNOME 42 (bukan libei). Consent lokal memilih
satu monitor dan kedua input. Capture PNG, scaling pixel/logical, Unicode keysym,
chord release, cancel, signal session Closed dan GNOME lock. Tidak menyimpan
restore token; takeover otomatis GNOME tidak tersedia. Shortcut GNOME dikonfigurasi
secara eksplisit lewat packaging/hotkey-linux.py, menjaga shortcut lain.

`native/windows.ps1`: window WinForms, shortcut Ctrl+Alt+P, low-level hooks untuk
Pause saat input fisik (mengabaikan injected flags). Windows backend memeriksa
input desktop dan menolak desktop selain Default. Seluruh perilaku Windows perlu
acceptance asli. Jangan mengklaim build PE membuktikan UAC/input/installer bekerja.

`frame.go`: connector interaktif mewajibkan screenshot baru sebelum tiap input,
30 detik, sekali pakai, terikat generasi, lease dan agent. MCP meneruskan frame/session/
monitor/scale metadata sebagai teks JSON di samping image. Core Execute/headless
sendiri tidak menerapkan guard ini. Ini bukan sandbox terhadap full-shell agent
atau proses lain yang sudah memiliki hak user yang sama.

`doctor`: JSON schema 1/teks, timeout total 12 detik/probe 5 detik, config regular
file bounded, diagnosis portal read-only, tidak mencetak raw URL/token/error.
Exit 1 untuk check belum ready termasuk needs_consent/unknown.

Packaging menambahkan dependency GUI Linux. Inno Setup source dan script build/
Authenticode Windows tersedia; sertifikat belum disediakan dan Windows build
installer belum dijalankan. Tidak boleh menyebut artifact sudah signed.

## Verifikasi dan pekerjaan berikutnya

`v0.1.0-preview.3` disiapkan tetapi belum terbit per 22 Desember 2026; lihat
`docs/RELEASE_PUBLISHING.md`.

Prerelease `v0.1.0-preview.2` (release ID 443154532, source e7ab765) terbit
12 November 2026 lewat upload manual pemilik: 10 aset terverifikasi lewat
unduhan publik. Ada tiga aset tambahan yang boleh dihapus; lihat
RELEASE_PUBLISHING.md. README menunjuk ke EXE, ZIP Windows dan DEB preview 2.

Sebelumnya: prerelease `v0.1.0-preview.1` (release ID 438021942)
sudah published dengan 10 aset, termasuk EXE portable, DEB dan ZIP Windows.
Source paket/tag: f054c36af62e1e7d42d561c90d793d07688cffe7. Semua aset diunduh
ulang dan SHA-256 cocok; link publik EXE/DEB/ZIP/checksum juga diperiksa tanpa
token. Publikasi dilakukan langsung, bukan melalui Actions; run 42474649905
terblokir billing. Jangan rerun workflow preview yang sama untuk mengganti aset;
rilis berikutnya memerlukan versi/tag/nama aset baru. Lihat RELEASE_PUBLISHING.md.
Jangan commit binary atau credential ke Git. Acceptance desktop asli tetap manual.

Lihat STATUS.md dan test-results.txt untuk hasil yang benar-benar dijalankan.
Tes baru: session_test.go, test_local_controls.py (GTK/Xvfb nyata, shell cancel,
offline Stop dan marker), test_portal_requests.py (Gio + fake portal), serta
test_portal_backend.py (GStreamer nyata + fake portal input).

Mock portal/Xvfb bukan GNOME. Acceptance Ubuntu 22.04 asli mencakup consent
accept/deny/revoke, lock/unlock, scaling/monitor/Unicode. Windows 11/10/Server,
installer, signature dan dua agent asli mengikuti MANUAL_ACCEPTANCE.md oleh user.
Takeover otomatis GNOME tidak tersedia; tombol dan shortcut adalah fallback nyata.
Backlog lanjutan mTLS, streaming, durable jobs, rate limit per-identitas, broker
UAC/RDP dan sebagainya belum diimplementasikan. Sejak 2026-11-12 ada limiter
autentikasi gagal per IP (`ratelimit.go`), rotasi audit, unit systemd contoh dan
workflow CI Go; lihat bagian review di STATUS.md.

Jalankan gofmt, race suite, vet dan packaging/build.sh sesuai AGENTS. Di workspace
ini Go berada di /workspace/scratch/go/bin; dependency X11/typelib uji diekstrak
ke scratch. Jangan commit dist, config, .env, Python caches atau credential.
