#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
umask 077
if [ -e .env ]; then
    printf '%s\n' '.env already exists. Keeping existing credentials.'
    exit 0
fi
command -v openssl >/dev/null
(set -C
    for name in POSTGRES_PASSWORD JWT_SECRET DEVICE_TOKEN OPERATOR_PASSWORD VIEWER_PASSWORD; do
        value=$(openssl rand -hex 32)
        printf '%s=%s\n' "$name" "$value"
    done
) > .env
printf '%s\n' 'Generated .env with local demo credentials.'
