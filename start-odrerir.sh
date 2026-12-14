#!/bin/sh
# Starts Odrerir and opens it in the browser. Needs Docker (Docker Desktop
# on a Mac or Windows). Safe to run again: it only starts what is stopped.
cd "$(dirname "$0")" || exit 1
if ! docker info >/dev/null 2>&1; then
  echo "Docker is not running. Start Docker Desktop, then try again."
  sleep 10
  exit 1
fi
echo "Starting Odrerir. The first start downloads it and takes a few minutes..."
docker compose up -d || { echo "Odrerir did not start. See the messages above."; sleep 30; exit 1; }
echo "Waiting for Odrerir to be ready..."
for _ in $(seq 1 120); do
  if [ "$(docker inspect -f '{{.State.Health.Status}}' odrerir-app-1 2>/dev/null)" = healthy ]; then
    url="https://localhost:${ODRERIR_PORT:-8443}"
    echo "Odrerir is running at $url"
    case "$(uname)" in
      Darwin) open "$url" ;;
      *) xdg-open "$url" >/dev/null 2>&1 || true ;;
    esac
    exit 0
  fi
  sleep 2
done
echo "Odrerir is taking long to start. Check the app container's logs in Docker Desktop."
sleep 30
exit 1
