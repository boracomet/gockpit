#!/bin/sh
# Makes ../static/codemirror.js out of the published npm packages. package-lock.json names every one of them with its
# checksum, and npm refuses a package that does not match. No package may run a script of its own while it is installed.
set -e
cd "$(dirname "$0")"
here=$PWD
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cp package.json package-lock.json editor.js "$work"
cd "$work"
npm ci --ignore-scripts --no-audit --no-fund
npm audit signatures
{
	echo "/*! CodeMirror 6 and its languages. Copyright (C) 2018 by Marijn Haverbeke and others, MIT licence: codemirror.LICENSE */"
	node_modules/.bin/esbuild editor.js --bundle --minify --format=iife --global-name=codeEditor --target=es2022 --legal-comments=none
} > "$here/../static/codemirror.js"
cp node_modules/@codemirror/state/LICENSE "$here/../static/codemirror.LICENSE"
ls -l "$here/../static/codemirror.js"
