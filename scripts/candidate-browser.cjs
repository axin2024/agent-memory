'use strict';

const assert = require('node:assert/strict');
const {mkdir} = require('node:fs/promises');
const {join} = require('node:path');
const {chromium} = require(process.env.MEMORY_TEST_PLAYWRIGHT || 'playwright');
const env = process.env;

async function verifyCandidates(browser, width) {
  const page = await browser.newPage({viewport: {width, height: 900}});
  const errors = [];
  page.on('pageerror', error => errors.push(error.message));
  try {
    page.setDefaultTimeout(5000);
    await page.goto(env.MEMORY_BROWSER_ORIGIN);
    await page.getByLabel('访问令牌').fill(env.MEMORY_BROWSER_OWNER);
    await page.getByRole('button', {name: '登录', exact: true}).press('Enter');
    const navigation = page.getByRole('button', {name: '候选审核', exact: true});
    await navigation.waitFor();
    await navigation.press('Enter');
    const reported = page.getByRole('region', {name: '用户明确陈述', exact: true});
    const inferred = page.getByRole('region', {name: '待判断推断', exact: true});
    const newFact = reported.getByRole('article', {name: 'units · 新事实，待确认', exact: true});
    const updated = reported.getByRole('article', {name: 'units · 与已有记忆冲突', exact: true});
    const model = inferred.getByRole('article', {name: 'language · 待判断推断', exact: true});
    await newFact.getByText('metric', {exact: true}).waitFor();
    await model.getByText('French', {exact: true}).waitFor();
    await model.getByText('use French', {exact: true}).waitFor();
    await model.getByText('应用 assistant · 会话 model-fixture · 段落 language-case', {exact: true}).waitFor();
    assert.equal(await inferred.getByRole('article').count(), 1);
    assert.equal(await reported.getByRole('article').count(), 2);
    await updated.getByRole('heading', {name: '当前生效 R1', exact: true}).waitFor();
    await updated.getByText('metric', {exact: true}).waitFor();
    await updated.getByText('imperial', {exact: true}).waitFor();
    await updated.getByText(/段落 previous-units$/).waitFor();
    await updated.getByText(/段落 updated-units$/).waitFor();
    const dates = await updated.locator('time').evaluateAll(items => items.map(item => item.dateTime));
    assert.equal(dates.length, 2);
    assert(Date.parse(dates[0]) < Date.parse(dates[1]), 'Old effective time must precede the new source time');
    const boxes = await updated.locator('.candidate-evidence').evaluateAll(items => items.map(item => ({x:item.offsetLeft, y:item.offsetTop})));
    if (width >= 1000) assert(boxes[0].x < boxes[1].x && boxes[0].y === boxes[1].y);
    else assert(boxes[0].y < boxes[1].y);
    assert(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth));
    assert.deepEqual(errors, []);
    if (env.MEMORY_TEST_EVIDENCE_DIR) {
      await mkdir(env.MEMORY_TEST_EVIDENCE_DIR, {recursive: true});
      await page.screenshot({path: join(env.MEMORY_TEST_EVIDENCE_DIR, `candidates-${width}.png`), fullPage: true});
    }
    console.log(`${width}px candidate groups, evidence, and comparable timestamps verified`);
  } finally {
    await page.context().close();
  }
}

async function verifyVersionedFact(browser, width) {
  const page = await browser.newPage({viewport: {width, height: 900}});
  const stale = await browser.newPage({viewport: {width, height: 900}});
  const reader = await browser.newPage({viewport: {width, height: 900}});
  const slot = 'version-card-' + width;
  const purpose = 'browser-review';
  const first = 'Read the weekly summary on Friday.';
  const updated = 'Read the weekly summary on Monday.';
  const besideVersion = (view, version) => view.locator('.panel').filter({
    has: view.getByRole('heading', {name: slot + ' · R' + version, exact: true}),
  });
  async function signIn(view) {
    view.setDefaultTimeout(5000);
    await view.goto(env.MEMORY_BROWSER_ORIGIN);
    await view.getByLabel('访问令牌').fill(env.MEMORY_BROWSER_OWNER);
    await view.getByRole('button', {name: '登录', exact: true}).press('Enter');
  }
  async function readShare(url, status) {
    const received = reader.waitForResponse(response => new URL(response.url()).pathname === '/api/shared');
    await reader.goto('about:blank');
    await reader.goto(url);
    assert.equal((await received).status(), status);
    if (status === 404) await reader.getByText('记录当前不可用', {exact: true}).waitFor();
  }
  async function share(card, version) {
    const links = card.getByLabel(version + ' 分享链接');
    const index = await links.count();
    await card.getByRole('button', {name: '分享 ' + version, exact: true}).press('Enter');
    await links.nth(index).waitFor();
    return links.nth(index).inputValue();
  }
  try {
    const seeded = await page.request.post(new URL('/api/edit', env.MEMORY_BROWSER_ORIGIN).href, {
      headers: {Authorization: 'Bearer ' + env.MEMORY_BROWSER_OWNER},
      data: {slot, purpose, value: first, key: 'fixture-' + slot, expected_version: 0},
    });
    assert.equal(seeded.status(), 200);
    assert.equal((await seeded.json()).version, 1);
    await Promise.all([signIn(page), signIn(stale)]);
    const before = besideVersion(page, 1);
    const beforeStale = besideVersion(stale, 1);
    await beforeStale.getByText(first, {exact: true}).waitFor();
    const oldLink = await share(before, 'R1');
    await readShare(oldLink, 200);
    await reader.getByText(first, {exact: true}).waitFor();
    await reader.getByText('版本 1', {exact: true}).waitFor();

    await before.getByRole('button', {name: '纠正 R1', exact: true}).press('Enter');
    const value = before.getByLabel('R1 的新内容');
    assert.equal(await value.evaluate(node => node === document.activeElement), true);
    await value.fill(updated);
    await before.getByRole('button', {name: '保存纠正', exact: true}).press('Enter');
    const after = besideVersion(page, 2);
    await after.getByText(updated, {exact: true}).waitFor();
    await readShare(oldLink, 404);
    const denial = stale.waitForResponse(response => new URL(response.url()).pathname === '/api/share');
    await beforeStale.getByRole('button', {name: '分享 R1', exact: true}).press('Enter');
    assert.equal((await denial).status(), 409);
    assert.equal(await beforeStale.getByLabel('R1 分享链接').count(), 0);

    const newLink = await share(after, 'R2');
    const otherLink = await share(after, 'R2');
    await readShare(newLink, 200);
    await reader.getByText(updated, {exact: true}).waitFor();
    await reader.getByText('版本 2', {exact: true}).waitFor();
    await page.getByRole('button', {name: '候选审核', exact: true}).press('Enter');
    await page.getByRole('button', {name: '当前记忆', exact: true}).press('Enter');
    const links = after.getByLabel('R2 分享链接');
    await links.nth(1).waitFor();
    assert.equal(await links.first().inputValue(), newLink);
    await after.getByRole('button', {name: '撤回 R2 链接', exact: true}).first().press('Enter');
    await after.getByText('R2 分享已撤回', {exact: true}).waitFor();
    await readShare(newLink, 404);
    await readShare(otherLink, 200);
    assert(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth));
    if (env.MEMORY_TEST_EVIDENCE_DIR) {
      await after.screenshot({path: join(env.MEMORY_TEST_EVIDENCE_DIR, `versioned-fact-${width}.png`), mask: [links]});
    }
    console.log(`${width}px correction, stale sharing rejection, and revocation of a single version-bound link verified`);
  } finally {
    await Promise.all([page, stale, reader].map(view => view.context().close()));
  }
}

async function run() {
  const browser = await chromium.launch({executablePath: env.MEMORY_TEST_CHROME, headless: true});
  try {
    for (const width of [1280, 390]) {
      await verifyCandidates(browser, width);
      await verifyVersionedFact(browser, width);
    }
  } finally {
    await browser.close();
  }
}

run().catch(error => {
  console.error(error);
  process.exitCode = 1;
});
