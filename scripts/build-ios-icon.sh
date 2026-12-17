#!/usr/bin/env bash
# Compatibility entry point. The opaque iOS artwork is the master for every platform.
set -euo pipefail
cd "$(dirname "$0")/.."
exec swift scripts/export-icons.swift
