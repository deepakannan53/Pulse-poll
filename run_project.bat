@echo off
title PULSE // POLL - Unified Server & Built-in Port Forwarder
echo ============================================================
echo   PULSE // POLL - Admin + Passwordless User + Auto-Tunnel
echo ============================================================

cd /d "%~dp0"

if not exist "backend\.env" (
    copy "backend\.env.example" "backend\.env" >nul
    echo [!] Created backend\.env from template. Please add MONGO_URI and REDIS_URL!
    notepad "backend\.env"
)

echo [1/3] Building React Frontend Bundle for Single-Port Hosting...
cd frontend
if not exist "node_modules" call npm install
call npm run build
cd ..

echo [2/3] Loading Environment & Starting Go Backend + Built-in Tunnel on :8080...
cd backend
powershell -NoProfile -Command "Get-Content .env | ForEach-Object { if ($_ -match '^([^#=]+)=(.*)$') { [System.Environment]::SetEnvironmentVariable($matches[1].Trim(), $matches[2].Trim().Trim('\"').Trim(\"'\"), 'Process') } }; go mod tidy; go run main.go"
pause
