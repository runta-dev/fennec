#!/bin/sh

installed_bundle_identical() {
  [ -d "$1/Contents" ] && [ -d "$2/Contents" ] &&
    diff -qr "$1" "$2" >/dev/null 2>&1
}
