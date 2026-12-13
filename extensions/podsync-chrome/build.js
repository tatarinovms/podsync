// Assemble an unpacked Chrome extension from the shared Firefox popup.
const fs = require('node:fs');
const path = require('node:path');

function buildChrome(output = path.join(__dirname, 'dist')) {
  const source = path.join(__dirname, '../podsync-firefox');
  const manifest = JSON.parse(fs.readFileSync(path.join(source, 'manifest.json'), 'utf8'));
  delete manifest.browser_specific_settings;
  manifest.minimum_chrome_version = '96'; // Promise-based permissions API in Manifest V3.

  fs.mkdirSync(path.join(output, 'icons'), { recursive: true });
  for (const file of ['lib.js', 'popup.js', 'popup.html', 'popup.css']) {
    fs.copyFileSync(path.join(source, file), path.join(output, file));
  }
  for (const icon of Object.values(manifest.icons)) {
    fs.copyFileSync(path.join(source, icon), path.join(output, icon));
  }
  fs.writeFileSync(path.join(output, 'manifest.json'), `${JSON.stringify(manifest, null, 2)}\n`);
  return output;
}

if (require.main === module) console.log(`Chrome extension: ${buildChrome()}`);
module.exports = buildChrome;
