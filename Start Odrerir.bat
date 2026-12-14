@echo off
rem Double-click to start Odrerir on Windows (needs Docker Desktop running).
cd /d "%~dp0"
docker info >nul 2>&1
if errorlevel 1 (
  echo Docker is not running. Start Docker Desktop, then try again.
  pause
  exit /b 1
)
echo Starting Odrerir. The first start downloads it and takes a few minutes...
docker compose up -d
if errorlevel 1 (
  echo Odrerir did not start. See the messages above.
  pause
  exit /b 1
)
echo Waiting for Odrerir to be ready...
:wait
for /f %%s in ('docker inspect -f "{{.State.Health.Status}}" odrerir-app-1') do if "%%s"=="healthy" goto ready
timeout /t 2 /nobreak >nul
goto wait
:ready
echo Odrerir is running at https://localhost:8443
start "" https://localhost:8443
