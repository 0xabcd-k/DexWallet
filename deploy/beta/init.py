"""Create once on the beta host. No credentials go into the release archive."""
import json
import os
import secrets
import subprocess
from pathlib import Path
from urllib.parse import urlsplit

os.umask(0o077)
private = Path("private")
private.mkdir(exist_ok=True)
if any(private.iterdir()):
    raise SystemExit("Refusing to replace existing credentials in private/")
host = urlsplit(next(s.split("WebURL: ", 1)[1] for s in Path("beta.yaml").read_text().splitlines() if "WebURL: " in s))
if host.scheme != "https" or host.hostname == "beta.example.invalid" or host.username:
    raise SystemExit("Set the HTTPS WebURL in beta.yaml first")


def save(name, body):
    with (private / name).open("x") as f:
        f.write(body + "\n")


def env(name, **values):
    save(name + ".env", "\n".join(f"{k}={v}" for k, v in values.items()))


accounts = {name: secrets.token_urlsafe(18) for name in ("beta1", "beta2")}
hashes = []
for name, password in accounts.items():
    digest = subprocess.check_output(
        ["docker", "run", "--rm", "-i", "--entrypoint", "caddy", "caddy:2.11.9-alpine", "hash-password"],
        input=password, text=True).strip()
    hashes.append(f"{name} {digest}")
save("testers", "\n".join(hashes))
save("accounts.json", json.dumps(accounts, indent=2))
project = dict(idx="dexwallet_beta", name="DexWallet 内测",
               webhook_url="http://dexwallet-beta-web:8081/v1/support/replies",
               api_key=secrets.token_hex(32), webhook_secret=secrets.token_hex(32))
save("project.json", json.dumps(project, ensure_ascii=False, indent=2))
app, migrate, redis = (secrets.token_hex(32) for _ in range(3))
env("db", MYSQL_DATABASE="dexwallet_beta", MYSQL_USER="wallet_migrate", MYSQL_PASSWORD=migrate,
    MYSQL_ROOT_PASSWORD=secrets.token_hex(32), APP_PASSWORD=app)
env("migrate", MYSQL_PASSWORD=migrate)
env("redis", REDISCLI_AUTH=redis)
env("simulation", DEXWALLET_TELEGRAM_BOT_TOKEN="beta_" + secrets.token_hex(32))
env("api", DEXWALLET_MYSQL_DSN=f"wallet_app:{app}@tcp(wallet-db:3306)/dexwallet_beta",
    DEXWALLET_REDIS_PASSWORD=redis, DEXWALLET_ID_SECRET=secrets.token_hex(16),
    DEXWALLET_AUTH_SECRET=secrets.token_hex(32), DEXWALLET_TOKEN_SECRET=secrets.token_hex(32),
    DEXWALLET_RECEIVE_CODE_SECRET=secrets.token_hex(32),
    DEXWALLET_SUPPORT_URL="https://" + host.netloc, DEXWALLET_SUPPORT_PROJECT_IDX=project["idx"],
    DEXWALLET_SUPPORT_API_KEY=project["api_key"], DEXWALLET_SUPPORT_WEBHOOK_SECRET=project["webhook_secret"])
