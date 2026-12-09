#!/usr/bin/env bash
set -euo pipefail

# Install and verify DuckDB and SQLite CLI binaries for the CI conformance suite.
# Every downloaded archive is verified against a pinned SHA-256 digest.

INSTALL_DIR="${INSTALL_DIR:-/usr/local/bin}"
TMP_DIR="$(mktemp -d)"
trap 'rm -rf "${TMP_DIR}"' EXIT

DUCKDB_VERSION="v1.1.3"
DUCKDB_URL="https://github.com/duckdb/duckdb/releases/download/${DUCKDB_VERSION}/duckdb_cli-linux-amd64.zip"
DUCKDB_SHA256="69217bb8f1c9fb57f7f7f0d366941f277c6490b3f9d58f3cfac1f2b36a4a95d1"

SQLITE_YEAR="2024"
SQLITE_VERSION="3470200"
SQLITE_URL="https://www.sqlite.org/${SQLITE_YEAR}/sqlite-tools-linux-x64-${SQLITE_VERSION}.zip"
SQLITE_SHA256="f21c39a93d4e31e39f1e98f91e3a094985a824423364042377052f592e415e4b"

if ! command -v duckdb >/dev/null 2>&1; then
  curl -fsSL "${DUCKDB_URL}" -o "${TMP_DIR}/duckdb.zip"
  echo "${DUCKDB_SHA256}  ${TMP_DIR}/duckdb.zip" | sha256sum -c -
  unzip -q "${TMP_DIR}/duckdb.zip" -d "${TMP_DIR}"
  install -m 0755 "${TMP_DIR}/duckdb" "${INSTALL_DIR}/duckdb"
fi

if ! command -v sqlite3 >/dev/null 2>&1; then
  curl -fsSL "${SQLITE_URL}" -o "${TMP_DIR}/sqlite.zip"
  echo "${SQLITE_SHA256}  ${TMP_DIR}/sqlite.zip" | sha256sum -c -
  unzip -q -j "${TMP_DIR}/sqlite.zip" "*/sqlite3" -d "${TMP_DIR}"
  install -m 0755 "${TMP_DIR}/sqlite3" "${INSTALL_DIR}/sqlite3"
fi
