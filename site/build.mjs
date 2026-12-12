// Builds the GitHub Pages site into site/dist with the latest release's download links.
// site/templates holds the page with {{NAME}} placeholders; open site/dist, not the template.
import { execFileSync } from 'node:child_process';
import { appendFileSync, cpSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const site = dirname(fileURLToPath(import.meta.url));
const root = resolve(site, '..');
const dist = resolve(site, 'dist');

const release = JSON.parse(execFileSync('gh', ['release', 'view', '--json', 'tagName,assets'], { cwd: root, encoding: 'utf8' }));
const repository = 'https://github.com/nuitsjp/token-dashboard';
const releaseVersion = release.tagName.slice(1);
const releasesURL = `${repository}/releases`;
// Keep the published v0 site intact until the first Dashboard release is available.
if (process.env.GITHUB_EVENT_NAME === 'push' && process.env.GITHUB_OUTPUT && releaseVersion.startsWith('0.')) {
  console.log('v1 公開後に Release ワークフローからサイトを更新します。');
  appendFileSync(process.env.GITHUB_OUTPUT, 'defer=true\n');
  process.exit(0);
}
function requiredAsset(name) {
  const asset = release.assets.find(item => item.name === name);
  if (!asset) throw new Error(`${release.tagName} に ${name} がありません。`);
  return asset;
}
const installer = requiredAsset(`token-dashboard-${releaseVersion}-amd64-setup.exe`);
const agentAssetURL = (os, arch) => requiredAsset(`token-dashboard-agent-${releaseVersion}-${os}-${arch}.zip`).url;
const values = {
  VERSION: releaseVersion,
  INSTALLER_URL: installer.url,
  INSTALLER_NAME: installer.name,
  INSTALLER_SIZE: `${(installer.size / 1024 / 1024).toFixed(1)} MB`,
  RELEASE_URL: `${releasesURL}/tag/${release.tagName}`,
  RELEASES_URL: releasesURL,
  AGENT_LINUX_AMD64_URL: agentAssetURL('linux', 'amd64'),
  AGENT_LINUX_ARM64_URL: agentAssetURL('linux', 'arm64'),
  AGENT_WINDOWS_AMD64_URL: agentAssetURL('windows', 'amd64'),
  AGENT_WINDOWS_ARM64_URL: agentAssetURL('windows', 'arm64'),
};

rmSync(dist, { recursive: true, force: true });
mkdirSync(dist);
const page = readFileSync(resolve(site, 'templates/index.html'), 'utf8');
writeFileSync(resolve(dist, 'index.html'), page.replace(/\{\{(\w+)\}\}/g, (_, key) => values[key]));
cpSync(resolve(site, 'assets'), resolve(dist, 'assets'), { recursive: true });
cpSync(resolve(root, 'docs/images'), resolve(dist, 'images'), { recursive: true });
console.log(`site/dist を作成しました（${release.tagName}: ${installer.name}）。`);
