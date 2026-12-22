Paket siap unduh untuk mencoba RelayDesk — tidak perlu membangun source sendiri.

### Pasang dengan 1 baris

Di dashboard gateway buat kode pairing, lalu jalankan di PC tujuan sebagai user desktop (bukan sudo/Administrator). Ganti alamat dan `KODE`:

```sh
# Linux amd64
curl -fsSL https://github.com/firefuck/connector-for-agent/releases/download/v0.1.0-preview.3/install.sh | sh -s -- --gateway http://10.20.0.10:8787 --code KODE
```

```powershell
# Windows x64, PowerShell
& ([scriptblock]::Create((irm https://github.com/firefuck/connector-for-agent/releases/download/v0.1.0-preview.3/install.ps1))) -Gateway http://10.20.0.10:8787 -Code KODE
```

Script mencocokkan SHA-256, memasang, pairing, lalu membuka menu terminal dalam keadaan **PAUSED**. Ketik `r` untuk mengizinkan agent, `p` untuk jeda, `q` untuk berhenti.

### Perubahan sejak preview 2

- **Menu terminal** (`relaydesk connector --terminal`): kontrol lokal tanpa window, dengan jeda otomatis berjangka (`r 30`), kick agent, log aksi dan pengaturan yang diingat.
- **Takeover di menu terminal**: connector jeda saat keyboard/mouse PC disentuh. Linux butuh akses `/dev/input` (grup `input`) atau sudo tanpa password; Windows tidak butuh persiapan.
- **GNOME Wayland di menu terminal**: izin share layar lewat dialog GNOME, bisa diingat dengan `consent on`.
- **Sesi permanen** (`--persistent`): agent memegang PC sampai ia selesai atau operator jeda/berhenti.
- **Akses root Linux** (`--root`, tool `system_exec_root`): mati secara default; butuh opt-in operator di PC **dan** izin tool di gateway. Aturan sudo yang ditawarkan memberi user desktop `NOPASSWD: ALL`; aktifkan hanya di PC yang memang boleh dikontrol penuh.
- Installer 1 baris, dan perintahnya muncul otomatis di dashboard setelah membuat kode pairing.
- Perbaikan race pada Resume, Pause/Stop, consent dan pembatalan perintah root.

### Upgrade

Pairing tetap tersimpan. Perbarui **gateway dan connector**: perintah 1 baris di dashboard, sesi permanen dan izin tool root baru ada di gateway preview 3. Connector preview 2 dan 3 tetap bisa tersambung ke gateway versi satunya untuk fungsi dasar.

Versi aplikasi dan paket DEB tetap `0.1.0`, jadi tambahkan `--reinstall`: `sudo apt install --reinstall ./relaydesk_0.1.0_amd64.deb` (installer 1 baris sudah melakukannya). Di Windows, tutup connector lalu ganti `relaydesk.exe`.

| Kebutuhan | File yang diunduh |
| --- | --- |
| Windows x64, langsung jalankan | **relaydesk.exe** — EXE portable |
| Windows x64, paket lengkap + script pemasangan | **RelayDesk-0.1.0-windows-amd64.zip** |
| Ubuntu/Debian amd64 | **relaydesk_0.1.0_amd64.deb** |
| Gateway/Linux portable | **relaydesk-linux-amd64** |
| Script perintah 1 baris | **install.sh**, **install.ps1** |

### Verifikasi dan status

- Source commit: `@COMMIT@`. `BUILDINFO.txt` berisi toolchain dan target build. `SHA256SUMS` berisi checksum seluruh aset; ini **bukan tanda tangan penerbit**. EXE **unsigned**.
- Diuji di Linux: race tests, vet, build paket, installer 1 baris (DEB dan portable), serta menu terminal di layar X11 virtual (screenshot, klik, ketik, takeover dengan perangkat input tiruan).
- **Belum diuji:** Windows asli (EXE, installer, takeover), GNOME Wayland asli (dialog, capture, input, izin yang diingat), dan keyboard/mouse fisik.
- Ini **preview**, bukan klaim siap produksi. UAC secure desktop dan RDP disconnected belum didukung.

[Panduan menu terminal](https://github.com/firefuck/connector-for-agent/blob/@COMMIT@/README.md#menu-terminal-tanpa-window) · [Panduan uji manual](https://github.com/firefuck/connector-for-agent/blob/@COMMIT@/docs/MANUAL_ACCEPTANCE.md) · [README](https://github.com/firefuck/connector-for-agent/blob/@COMMIT@/README.md)
