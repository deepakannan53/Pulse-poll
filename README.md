# PULSE // POLL — Real-Time Live Polling System (v3.0)

[![Go Version](https://img.shields.io/badge/Go-1.22+-00ADD8?style=flat&logo=go)](https://go.dev/)
[![React](https://img.shields.io/badge/React-18-61DAFB?style=flat&logo=react)](https://react.dev/)
[![MongoDB Atlas](https://img.shields.io/badge/MongoDB-Atlas-47A248?style=flat&logo=mongodb)](https://www.mongodb.com/atlas)
[![Upstash Redis](https://img.shields.io/badge/Upstash-Redis%20TLS-DC382D?style=flat&logo=redis)](https://upstash.com/)

**PULSE // POLL** is a high-concurrency, low-latency real-time audience polling and live telemetry platform engineered with **React (Vite)**, **Go (Gin)**, **MongoDB Atlas**, and **Upstash Redis**. Designed with a minimalist, orientation-adaptive Nothing OS dot-matrix and glassmorphism interface, it features an **in-built public port forwarder** and strict **Admin vs. Passwordless Voter** role separation.

---

## Key Features

- **Strict Role Separation (Admin vs. Passwordless Voter):**
  - **Admin Console (`ADMIN // CONSOLE`):** Protected by JWT-backed username and password authentication (`POST /api/admin/login`). Admins create polls, open or close live ballots, delete polls, and manage public share links.
  - **Passwordless Voter Portal (`USER // VOTE`):** Participants require **no username, no password, and no registration**. External voters open the shared `/poll/<id>` URL and cast ballots in one click while Redis enforces single-vote-per-device integrity.
- **In-Built Public Port Forwarding:**
  - Automatically spawns a public HTTPS/WSS tunnel (`cloudflared` quick tunnel or `npx localtunnel` fallback) at startup, capturing the live public domain and embedding it directly into one-click shareable poll links.
- **Unified Single-Port Gateway (`:8080`):**
  - The Go Gin backend serves the compiled React production bundle (`frontend/dist`), REST API (`/api/*`), and WebSocket stream (`/ws/:id`) on a single port, eliminating CORS issues and enabling encrypted WebSockets over a single tunnel.
- **Sub-Millisecond Real-Time Vote Engine:**
  - Upstash Redis executes atomic `HINCRBY` vote increments, prevents duplicate device voting via Redis sets (`SADD`), and broadcasts live tallies over Pub/Sub channels while MongoDB Atlas persists durable poll records.

---

## System Architecture & Tech Stack

| Layer | Technology | Role in System |
| :--- | :--- | :--- |
| **Frontend Client** | React 18, Vite, Native WebSockets, CSS Grid | Dual-mode UI: Passwordless Voter ballot stream & JWT-protected Admin Console. |
| **Unified Gateway** | Go 1.22+, Gin Framework, Gorilla WebSocket | Serves static SPA assets, REST routes, WebSocket hubs, and background tunnel process on `:8080`. |
| **Real-Time Engine** | Upstash Redis (TLS TCP `rediss://`) | Atomic `HINCRBY` vote counters, `SADD` duplicate voter prevention, and Pub/Sub live fan-out. |
| **Persistent Storage** | MongoDB Atlas (`mongodb+srv://`) | Stores bcrypt-hashed Admin credentials, poll definitions, and asynchronous vote snapshots. |

### Data Flow Overview
1. **Bootstrap:** Go connects to MongoDB Atlas and Upstash Redis (`rediss://`), seeds the default Admin user from `backend/.env`, and launches the built-in public port forwarder.
2. **Broadcast:** An Admin logs in, creates a poll, and copies the auto-generated public link (`https://<tunnel-domain>/poll/<poll_id>`).
3. **Live Sync:** Voters open the link without logging in, establishing a WebSocket connection (`WS /ws/:id`). Each ballot triggers an atomic Redis increment and Pub/Sub broadcast, updating progress bars across all screens instantaneously.

---

## Directory Structure

```text
pulse-live-poll-v3/
├── .gitignore               # Excludes backend/.env, node_modules, dist, and compiled binaries
├── README.md                # Project documentation and setup guide
├── run_project.bat          # Windows one-click build & launch script
├── backend/
│   ├── .env                 # Local environment secrets (not committed to Git)
│   ├── .env.example         # Environment configuration template
│   ├── go.mod               # Go module dependencies
│   ├── go.sum               # Dependency checksums
│   └── main.go              # Unified Go server, Admin auth, Redis Pub/Sub, WebSocket hub & Auto-Tunnel
└── frontend/
    ├── dist/                # Production React build served by Go on :8080
    ├── index.html           # Root HTML shell & fonts
    ├── package.json         # React & Vite dependencies
    ├── vite.config.js       # Vite configuration & dev proxy
    └── src/
        ├── App.jsx          # Voter Portal, Admin Console & Tunnel controls
        ├── App.css          # Nothing OS dot-matrix & glassmorphism styling
        └── main.jsx         # React DOM mount point
```

---

## Pre-Run Setup & Configuration

### 1. Prerequisites
- **Go:** `v1.22+` (`go version`)
- **Node.js & npm:** `v20.19+` or `v22.12+` (`node -v`)
- **MongoDB Atlas:** Free M0 cluster with an alphanumeric database user (`readWriteAnyDatabase` role) and IP Access List configured.
- **Upstash Redis:** Free serverless Redis database with **TLS enabled** (`rediss://` TCP endpoint on port `6379`).

### 2. Configure `backend/.env`
Copy `backend/.env.example` to `backend/.env` and populate your credentials (do **not** wrap values in quotes):

```env
PORT=8080
MONGO_URI=mongodb+srv://<db_username>:<db_password>@<cluster-host>.mongodb.net/?retryWrites=true&w=majority
MONGO_DB=pulse_polling
REDIS_URL=rediss://default:<upstash_tcp_token>@<upstash_endpoint>.upstash.io:6379
JWT_SECRET=pulse_secret_2026
ADMIN_USERNAME=admin
ADMIN_PASSWORD=admin123
AUTO_TUNNEL=true
```

> **Important:** Ensure `REDIS_URL` starts with `rediss://` (two `s` letters for TLS) and does not contain `redis-cli --tls -u`.

---

## How to Run Locally (Windows / VS Code)

### Option A: One-Click Launcher (Recommended)
Double-click **`run_project.bat`** in the root folder (or run `.\run_project.bat` in VS Code's terminal). It automatically:
1. Installs frontend dependencies and builds `frontend/dist`.
2. Loads `backend/.env` into the process environment.
3. Launches the unified Go server on `http://localhost:8080` and starts the built-in public tunnel.

### Option B: Manual Split Commands
```powershell
# 1. Build the React frontend bundle
cd frontend
npm install
npm run build

# 2. Load .env and start the Go Unified Gateway
cd ..\backend
Get-Content .env | ForEach-Object { if ($_ -match "^([^#=]+)=(.*)$") { [System.Environment]::SetEnvironmentVariable($matches[1].Trim(), $matches[2].Trim().Trim('"').Trim("'"), "Process") } }
go mod tidy
go run main.go
```

Open `http://localhost:8080`, click **ADMIN // CONSOLE**, sign in with `ADMIN_USERNAME` and `ADMIN_PASSWORD`, create a poll, and copy the generated public URL to share with voters.

---

## Hosting Online via GitHub

### 1. GitHub Codespaces (Instant Cloud Environment)
1. Push this repository to GitHub (ensuring `backend/.env` is ignored via `.gitignore`).
2. Click **Code → Codespaces → Create codespace on main**.
3. Create `backend/.env` inside the Codespace, run `cd frontend && npm install && npm run build && cd ../backend && go run main.go`, and set port `8080` visibility to **Public** in the **Ports** tab.

### 2. Permanent Cloud Deployment (Render / Railway)
Connect your GitHub repository to **Render** or **Railway** as a Web Service:
- **Build Command:** `cd frontend && npm install && npm run build && cd ../backend && go build -o server .`
- **Start Command:** `cd backend && ./server`
- **Environment Variables:** Add `MONGO_URI`, `MONGO_DB`, `REDIS_URL`, `JWT_SECRET`, `ADMIN_USERNAME`, `ADMIN_PASSWORD`, and `AUTO_TUNNEL=false`.

---

## API & WebSocket Endpoints

| Method | Endpoint | Auth | Description |
| :--- | :--- | :--- | :--- |
| `GET` | `/health` | Public | Server liveness, tech stack, and tunnel status. |
| `GET` | `/api/tunnel` | Public | Returns the active public tunnel URL and provider. |
| `POST` | `/api/admin/login` | Public | Authenticates Admin credentials and issues a 24h JWT. |
| `POST` | `/api/admin/polls` | Admin JWT | Creates a new poll in MongoDB and initializes Redis counters. |
| `PATCH` | `/api/admin/polls/:id/toggle` | Admin JWT | Opens or closes voting on an existing poll. |
| `DELETE` | `/api/admin/polls/:id` | Admin JWT | Deletes a poll from MongoDB and purges Redis keys. |
| `GET` | `/api/polls` | Public | Lists all polls with live Redis vote tallies. |
| `POST` | `/api/polls/:id/vote` | Public | Submits a passwordless vote (1 per device) and triggers Pub/Sub broadcast. |
| `WS` | `/ws/:id` | Public | Real-time WebSocket stream for live tally updates. |
