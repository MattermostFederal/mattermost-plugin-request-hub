/**
 * Capture Request Hub System Console configuration screenshots.
 *
 * Usage:
 *   MM_URL=http://localhost:8065 MM_ADMIN=sysadmin MM_PASSWORD='Sys@dmin-sample1' \
 *   node scripts/capture-admin-console-screenshots.mjs
 */
import fs from 'node:fs';
import path from 'node:path';
import {fileURLToPath} from 'node:url';
import {createRequire} from 'node:module';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(__dirname, '..');
const require = createRequire(path.join(root, 'webapp/package.json'));
const {chromium} = require('playwright');

const MM_URL = process.env.MM_URL || 'http://localhost:8065';
const ADMIN = process.env.MM_ADMIN || 'sysadmin';
const PASSWORD = process.env.MM_PASSWORD || 'Sys@dmin-sample1';
const PLUGIN_PATH = 'admin_console/plugins/plugin_com.mattermostfederal.mattermost-plugin-request-hub';
const MM_ORIGIN = new URL(MM_URL);
const COOKIE_DOMAIN = MM_ORIGIN.hostname;
const COOKIE_SECURE = MM_ORIGIN.protocol === 'https:';

const OUT = path.join(root, 'docs/images/admin');
const OUT_HELP = path.join(root, 'public/help/images/admin');
fs.mkdirSync(OUT, {recursive: true});
fs.mkdirSync(OUT_HELP, {recursive: true});

async function login(page) {
  const resp = await page.context().request.post(`${MM_URL}/api/v4/users/login`, {
    data: {login_id: ADMIN, password: PASSWORD},
  });
  if (!resp.ok()) {
    throw new Error(`login failed: ${resp.status()} ${await resp.text()}`);
  }
  const token = resp.headers().token;
  const user = await resp.json();
  await page.context().addCookies([
    {name: 'MMAUTHTOKEN', value: token, domain: COOKIE_DOMAIN, path: '/', secure: COOKIE_SECURE},
    {name: 'MMUSERID', value: user.id, domain: COOKIE_DOMAIN, path: '/', secure: COOKIE_SECURE},
    {name: 'MMCSRF', value: token, domain: COOKIE_DOMAIN, path: '/', secure: COOKIE_SECURE},
  ]);
  await page.addInitScript(() => {
    window.localStorage.setItem('__landingPageSeen__', 'true');
    window.localStorage.setItem('was_landing', 'true');
  });
}

async function writeBoth(fileName, buf) {
  fs.writeFileSync(path.join(OUT, fileName), buf);
  fs.writeFileSync(path.join(OUT_HELP, fileName), buf);
  console.log('wrote', fileName);
}

async function shotClip(page, clip, fileName) {
  const buf = await page.screenshot({clip, animations: 'disabled'});
  await writeBoth(fileName, buf);
}

async function shotLocator(page, locator, fileName, pad = 12) {
  await locator.waitFor({state: 'visible', timeout: 20000});
  await locator.scrollIntoViewIfNeeded().catch(() => {});
  const box = await locator.boundingBox();
  if (!box) {
    throw new Error(`no box for ${fileName}`);
  }
  const vw = page.viewportSize()?.width ?? 1440;
  const vh = page.viewportSize()?.height ?? 1100;
  await shotClip(page, {
    x: Math.max(0, box.x - pad),
    y: Math.max(0, box.y - pad),
    width: Math.min(vw - Math.max(0, box.x - pad), box.width + pad * 2),
    height: Math.min(vh - Math.max(0, box.y - pad), box.height + pad * 2),
  }, fileName);
}

const browser = await chromium.launch({headless: true});
try {
const context = await browser.newContext({viewport: {width: 1440, height: 1100}});
const page = await context.newPage();
await login(page);

await page.goto(`${MM_URL}/${PLUGIN_PATH}`, {waitUntil: 'domcontentloaded'});
await page.waitForTimeout(3000);

// Wait for DocsBanner or a known section
const ready = page.getByText(/Self-Hosted Request Hub Documentation|Approval routing|Approval team|Mattermost Request Hub/i).first();
await ready.waitFor({timeout: 30000});
await page.waitForTimeout(800);

// 1) Docs banner at top of System Console plugin page
const banner = page.getByText('Self-Hosted Request Hub Documentation').locator('xpath=ancestor::div[contains(@style,\"linear-gradient\") or contains(@style,\"border-left\")][1]').first();
if (await banner.count() && await banner.isVisible().catch(() => false)) {
  await shotLocator(page, banner, 'mattermost-admin-docs-banner.png', 8);
} else {
  // Fallback: clip around the Open Documentation button
  const openDocs = page.getByRole('link', {name: /Open Documentation/i}).first();
  if (await openDocs.count()) {
    const box = await openDocs.boundingBox();
    if (box) {
      await shotClip(page, {
        x: Math.max(0, box.x - 40),
        y: Math.max(0, box.y - 80),
        width: Math.min(900, (page.viewportSize()?.width ?? 1440) - box.x + 40),
        height: 180,
      }, 'mattermost-admin-docs-banner.png');
    }
  }
}

// 2) Full settings content column
const panel = page.locator('.admin-console__wrapper, .wrapper--fixed, #adminConsoleWrapper').first();
await shotLocator(page, panel, 'mattermost-admin-settings.png', 4);

// 3) Approval routing section (should show Request Hub team)
const approvalHeading = page.getByText('Approval routing', {exact: true}).first();
await approvalHeading.scrollIntoViewIfNeeded();
await page.waitForTimeout(400);
const approvalSection = page.locator('xpath=//*[normalize-space()=\"Approval routing\"]/ancestor::*[contains(@class,\"section\") or contains(@class,\"AdminSection\") or self::section][1]').first();
if (await approvalSection.count()) {
  await shotLocator(page, approvalSection, 'mattermost-admin-approval-routing.png', 12);
} else {
  // Clip from Approval routing through Team Admins toggle. Measure both boxes
  // at one scroll position so document Y coords stay consistent.
  const endLabel = page.getByText(/Per-team approval channels|Team Admins can approve requests/i).first();
  await approvalHeading.scrollIntoViewIfNeeded();
  await page.waitForTimeout(200);
  const start = await approvalHeading.boundingBox();
  const end = await endLabel.boundingBox();
  if (start && end) {
    const top = Math.min(start.y, end.y);
    const bottom = Math.max(start.y + start.height, end.y + end.height);
    await shotClip(page, {
      x: Math.max(0, Math.min(start.x, end.x) - 16),
      y: Math.max(0, top - 16),
      width: Math.min(920, (page.viewportSize()?.width ?? 1440) - Math.min(start.x, end.x) + 16),
      height: Math.min(640, bottom - top + 80),
    }, 'mattermost-admin-approval-routing.png');
  }
}

// Confirm Request Hub appears in the approval team picker area
const teamText = page.getByText(/Request Hub/i).first();
if (await teamText.isVisible().catch(() => false)) {
  console.log('confirmed Request Hub team visible on page');
} else {
  console.warn('WARNING: Request Hub team text not found on System Console page');
}

// 4) Allowed request types
const allowedHeading = page.getByText('Allowed request types', {exact: true}).first();
if (await allowedHeading.count()) {
  await allowedHeading.scrollIntoViewIfNeeded();
  await page.waitForTimeout(300);
  const start = await allowedHeading.boundingBox();
  if (start) {
    await shotClip(page, {
      x: Math.max(0, start.x - 16),
      y: Math.max(0, start.y - 16),
      width: Math.min(920, (page.viewportSize()?.width ?? 1440) - start.x + 16),
      height: 520,
    }, 'mattermost-admin-allowed-requests.png');
  }
}

// 5) Channel prefixes section
const prefixHeading = page.getByText(/Channel name prefixes|Channel domain prefixes|Channel prefixes/i).first();
if (await prefixHeading.count()) {
  await prefixHeading.scrollIntoViewIfNeeded();
  await page.waitForTimeout(400);
  const prefixAncestor = prefixHeading.locator('xpath=ancestor::*[contains(@class,\"section\") or contains(@class,\"form-group\") or self::section][1]');
  const prefixTarget = (await prefixAncestor.count()) === 1 ? prefixAncestor : prefixHeading;
  await shotLocator(page, prefixTarget, 'mattermost-admin-prefixes.png', 20);
  await shotLocator(page, panel, 'mattermost-admin-prefix-preview.png', 4);
}

console.log('done');
} finally {
  await browser.close();
}
