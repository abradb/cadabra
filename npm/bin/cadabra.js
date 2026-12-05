#!/usr/bin/env node
'use strict';

// npm links package commands before running postinstall, so the command has to be a
// file that ships in the package. This launcher runs the native binary that
// install.js downloaded into native/.

const { spawnSync } = require('child_process');
const fs = require('fs');
const path = require('path');

const exe = path.join(__dirname, '..', 'native', process.platform === 'win32' ? 'cadabra.exe' : 'cadabra');

if (!fs.existsSync(exe)) {
  console.error('cadabra: the cadabra binary is missing. It is downloaded when the package is installed,');
  console.error('so reinstall with install scripts enabled: npm install -g @abradb/cadabra');
  process.exit(1);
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
