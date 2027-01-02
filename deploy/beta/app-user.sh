# Sourced by the MySQL image only on initialization of a new volume.
[[ "$APP_PASSWORD" =~ ^[0-9a-f]{64}$ ]] || exit 1
docker_process_sql <<SQL
CREATE USER 'wallet_app'@'%' IDENTIFIED BY '${APP_PASSWORD}';
GRANT SELECT, INSERT, UPDATE, DELETE ON \`dexwallet\_beta\`.* TO 'wallet_app'@'%';
SQL
