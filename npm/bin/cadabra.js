#!/usr/bin/env node
'use strict';

// npm links package commands before running postinstall, so the command has to be a
// file that ships in the package. This launcher runs the native binary that
// install.js downloads into native/.

const { spawnSync } = require('child_process');
const fs = require('fs');
const path = require('path');

const exe = path.join(__dirname, '..', 'native', process.platform === 'win32' ? 'cadabra.exe' : 'cadabra');

// npm can skip install scripts (--ignore-scripts, or its allowScripts policy), in
// which case the binary was never downloaded. Download it on first use instead.
if (!fs.existsSync(exe)) {
  const install = spawnSync(process.execPath, [path.join(__dirname, '..', 'install.js')], { stdio: 'inherit' });
  if (install.status !== 0 || !fs.existsSync(exe)) {
    console.error('cadabra: could not download the cadabra binary. Check your network connection and that');
    console.error(`you can write to ${path.dirname(exe)}, or reinstall: npm install -g @abradb/cadabra`);
    process.exit(1);
  }
}

const result = spawnSync(exe, process.argv.slice(2), { stdio: 'inherit' });

if (result.error) {
  console.error(`cadabra: ${result.error.message}`);
  process.exit(1);
}
if (result.signal) {
  process.kill(process.pid, result.signal);
}
process.exit(result.status === null ? 1 : result.status);
