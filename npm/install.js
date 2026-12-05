'use strict';

// Downloads the cadabra binary for this platform from the GitHub release matching this
// package's version, verifies it against the release's checksums.txt, and unpacks it
// into native/. bin/cadabra.js runs it from there. Runs as postinstall, or from
// bin/cadabra.js on first use if npm skipped install scripts. Progress goes to stderr so
// it never mixes with the output of the command being run.

const { execFileSync } = require('child_process');
const crypto = require('crypto');
const fs = require('fs');
const https = require('https');
const path = require('path');

const { version } = require('./package.json');

const REPO = 'abradb/cadabra';
const PLATFORMS = { darwin: 'darwin', linux: 'linux', win32: 'windows' };
const ARCHES = { x64: 'amd64', arm64: 'arm64' };

function fail(message) {
  console.error(`cadabra: ${message}`);
  process.exit(1);
}

function download(url, redirects = 5) {
  return new Promise((resolve, reject) => {
    https
      .get(url, { headers: { 'User-Agent': 'cadabra-npm-installer' } }, (res) => {
        const { statusCode, headers } = res;
        if (statusCode >= 300 && statusCode < 400 && headers.location && redirects > 0) {
          res.resume();
          resolve(download(new URL(headers.location, url).toString(), redirects - 1));
          return;
        }
        if (statusCode !== 200) {
          res.resume();
          reject(new Error(`downloading ${url} failed: HTTP ${statusCode}`));
          return;
        }
        const chunks = [];
        res.on('data', (chunk) => chunks.push(chunk));
        res.on('end', () => resolve(Buffer.concat(chunks)));
        res.on('error', reject);
      })
      .on('error', reject);
  });
}

async function main() {
  const platform = PLATFORMS[process.platform];
  const arch = ARCHES[process.arch];
  if (!platform || !arch) {
    fail(`unsupported platform: ${process.platform}/${process.arch}`);
  }

  const archive = `cadabra_${version}_${platform}_${arch}${platform === 'windows' ? '.zip' : '.tar.gz'}`;
  const baseURL = `https://github.com/${REPO}/releases/download/v${version}`;

  console.error(`Downloading cadabra v${version} for ${platform}/${arch}...`);
  const [data, checksums] = await Promise.all([
    download(`${baseURL}/${archive}`),
    download(`${baseURL}/checksums.txt`),
  ]);

  const entry = checksums
    .toString()
    .split('\n')
    .map((line) => line.trim().split(/\s+/))
    .find(([, name]) => name === archive);
  if (!entry) {
    fail(`checksums.txt has no entry for ${archive}`);
  }
  const actual = crypto.createHash('sha256').update(data).digest('hex');
  if (actual !== entry[0]) {
    fail(`checksum mismatch for ${archive}`);
  }

  const nativeDir = path.join(__dirname, 'native');
  fs.rmSync(nativeDir, { recursive: true, force: true });
  fs.mkdirSync(nativeDir, { recursive: true });
  const archivePath = path.join(nativeDir, archive);
  fs.writeFileSync(archivePath, data);

  // tar handles .tar.gz on macOS and Linux. On Windows use the bsdtar that ships in
  // System32, which also reads .zip (a Git for Windows tar earlier on PATH would not).
  const tar =
    platform === 'windows'
      ? path.join(process.env.SystemRoot || 'C:\\Windows', 'System32', 'tar.exe')
      : 'tar';
  execFileSync(tar, ['-xf', archivePath, '-C', nativeDir], { stdio: 'inherit' });
  fs.unlinkSync(archivePath);

  const exe = path.join(nativeDir, platform === 'windows' ? 'cadabra.exe' : 'cadabra');
  if (!fs.existsSync(exe)) {
    fail(`${path.basename(exe)} not found in ${archive}`);
  }
  if (platform !== 'windows') {
    fs.chmodSync(exe, 0o755);
  }
  console.error(`cadabra v${version} installed.`);
}

main().catch((err) => fail(err.message));
