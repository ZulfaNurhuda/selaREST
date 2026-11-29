<div align="center">

<img src="assets/logo.png" alt="Logo selaREST" width="120">

# selaREST

Layanan inti pendamping wellbeing harian: check-in, tren, literasi kesehatan, dan panduan kunjungan sehat.

Tugas Besar II3160 Teknologi Sistem Terintegrasi × II3140 Pengembangan Web dan Aplikasi Mobile, konteks **Health & Wellbeing**

[![ci](https://github.com/ZulfaNurhuda/selaREST/actions/workflows/ci.yml/badge.svg)](https://github.com/ZulfaNurhuda/selaREST/actions/workflows/ci.yml)
![Go](https://img.shields.io/badge/Go-1.27-00ADD8?style=flat-square&logo=go&logoColor=white)
![SQLite](https://img.shields.io/badge/SQLite-modernc-003B57?style=flat-square&logo=sqlite&logoColor=white)
![Docker](https://img.shields.io/badge/Docker-ready-2496ED?style=flat-square&logo=docker&logoColor=white)
![OpenAPI](https://img.shields.io/badge/OpenAPI-3-6BA539?style=flat-square&logo=openapiinitiative&logoColor=white)
[![Conventional Commits](https://img.shields.io/badge/Conventional_Commits-1.0.0-FE5196?style=flat-square&logo=conventionalcommits&logoColor=white)](https://www.conventionalcommits.org/en/v1.0.0/)

[Tentang](#tentang) · [Arsitektur](#arsitektur) · [Memulai](#memulai) · [Konfigurasi](#konfigurasi) · [API](#api) · [Pengujian](#pengujian) · [Deploy](#deploy)

</div>

---

## Tentang

selaREST menyimpan akun, check-in harian, katalog topik kesehatan, progres literasi, hasil kuis, dan penanda destinasi untuk konteks Health & Wellbeing. Layanan ini juga membuka API bagi konteks lain, misalnya katalog topik kesehatan, fasilitas kesehatan terdekat, dan kesiapan kunjungan.

- Check-in mood, energi, tidur, dan stres beserta tren
- Katalog topik kesehatan dengan materi yang ditulis penyedia AI
- Rekomendasi dan progres literasi
- Fasilitas kesehatan terdekat (Overpass) dan skor akses
- Kesiapan kunjungan dari cuaca (Open-Meteo) dan rute (OSRM)
- Autentikasi JWT, *refresh token*, *token exchange*, dan API key klien

## Arsitektur

```mermaid
flowchart LR
    subgraph Health
        A1[Selaras<br/>app] --> I1[Selaras<br/>IL] --> C1[(selaREST)]
    end
    subgraph Tourism
        A2[ExploreYuk<br/>app] --> I2[ExploreYuk<br/>IL] --> C2[(exPORTyaks)]
    end
    subgraph Education
        A3[Kriwils<br/>app] --> I3[Kriwils<br/>IL] --> C3[(kriWHEELS)]
    end
    I1 -.-> C2 & C3
    I2 -.-> C1 & C3
    I3 -.-> C1 & C2
    classDef here stroke-width:4px
    class C1 here
```

Garis penuh adalah jalur milik konteks sendiri, garis putus-putus adalah integrasi lintas konteks. Aplikasi hanya memanggil *integration layer* (IL) miliknya, dan tiap layanan inti memiliki datanya sendiri.

### Struktur Repositori

```
.
cmd/            entry point
internal/       auth, config, domain, httpx, store
migrations/     skema SQL
api/openapi/    kontrak API
deploy/stb/     compose dan contoh env
```

## Memulai

Prasyarat: [Go](https://go.dev/dl/) 1.27 atau lebih baru. Docker bersifat opsional.

```powershell
git clone https://github.com/ZulfaNurhuda/selaREST.git
```

```powershell
cd selaREST
```

Jalankan lokal (PowerShell). Rahasia dapat dibuat dengan `openssl rand -base64 32`.

```powershell
$env:PUBLIC_BASE_URL = "http://localhost:8080"
$env:KEY_ENCRYPTION_SECRET = "<base64 32 byte>"
$env:PAIRWISE_SECRET = "<base64 32 byte>"
$env:DB_PATH = "data/app.db"
$env:LLM_BASE_URL = "<url penyedia AI>"
$env:LLM_API_KEY = "<kunci>"
$env:LLM_MODEL = "<model>"
$env:CONTENT_PROMPT_PATH = "CONTENT_PROMPT.txt"
New-Item -ItemType Directory -Force data
go run ./cmd/core serve
```

## Konfigurasi

Seluruh konfigurasi berasal dari *environment variable*. Daftar lengkap ada di [`deploy/stb/.env.example`](deploy/stb/.env.example).

| Variabel | Keterangan |
|---|---|
| `PUBLIC_BASE_URL` | alamat publik layanan (wajib) |
| `KEY_ENCRYPTION_SECRET`, `PAIRWISE_SECRET` | 32 byte acak dalam base64 (wajib) |
| `LLM_BASE_URL`, `LLM_API_KEY`, `LLM_MODEL` | penyedia AI penulis materi (wajib) |
| `TRUSTED_ISSUERS` | penerbit token konteks lain yang dipercaya |
| `EXCHANGE_ALLOW` | pasangan audiens dan *scope* yang boleh ditukar |
| `HTTP_ADDR` | alamat dengar, bawaan `:8080` |
| `DB_PATH` | lokasi berkas SQLite |

## API

Kontrak lengkap: [`api/openapi/core.yaml`](api/openapi/core.yaml). Ringkasan *path*:

| Kelompok | Path |
|---|---|
| Sistem | `/health` `/clients` |
| Autentikasi | `/auth/register` `/auth/login` `/auth/refresh` `/auth/logout` `/auth/token/exchange` `/me` |
| Wellbeing | `/checkins` `/wellbeing/trend` |
| Literasi | `/health-topics` `/health-topics/{id}` `/literacy/recommendations` `/literacy/progress` `/literacy/results` |
| Kunjungan | `/bookmarks` `/facilities/nearby` `/facilities/access-score` `/visit-readiness` `/me/visit-readiness` |

## Pengujian

```powershell
go test ./...
```

CI menjalankan `task ci` (lint, uji dengan *race detector*, *build*) lalu membangun *image* `linux/arm64`.

## Deploy

Target deploy adalah STB (`linux/arm64`) di balik *tunnel*. Salin `deploy/stb/.env.example` menjadi `deploy/stb/.env`, isi nilainya, lalu jalankan:

```powershell
docker compose -f deploy/stb/compose.yaml up -d --build
```

*Port* hanya terikat ke `127.0.0.1` (`HOST_PORT=8081`). Berkas `.env` tidak boleh masuk repositori.

## Repositori Terkait

| Konteks | Aplikasi + IL | Layanan inti |
|---|---|---|
| Health & Wellbeing | [Selaras](https://github.com/ZulfaNurhuda/Selaras) | **selaREST** (repo ini) |
| Education | [Kriwils](https://github.com/ZulfaNurhuda/Kriwils) | [kriWHEELS](https://github.com/ZulfaNurhuda/kriWHEELS) |
| Tourism | [ExploreYuk](https://github.com/ZulfaNurhuda/ExploreYuk) | [exPORTyaks](https://github.com/ZulfaNurhuda/exPORTyaks) |
