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
    await model.getByText('应用 assistant · 会话 model-fixture · 来源 language-case', {exact: true}).waitFor();
    assert.equal(await inferred.getByRole('article').count(), 1);
    assert.equal(await reported.getByRole('article').count(), 2);
    await updated.getByRole('heading', {name: '当前生效 R1', exact: true}).waitFor();
    await updated.getByText('metric', {exact: true}).waitFor();
    await updated.getByText('imperial', {exact: true}).waitFor();
    await updated.getByText(/来源 previous-units$/).waitFor();
    await updated.getByText(/来源 updated-units$/).waitFor();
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

async function run() {
  const browser = await chromium.launch({executablePath: env.MEMORY_TEST_CHROME, headless: true});
  try {
    for (const width of [1280, 390]) await verifyCandidates(browser, width);
  } finally {
    await browser.close();
  }
}

run().catch(error => {
  console.error(error);
  process.exitCode = 1;
});
