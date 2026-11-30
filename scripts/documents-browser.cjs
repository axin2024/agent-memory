'use strict';

const assert = require('node:assert/strict');
const { mkdir } = require('node:fs/promises');
const { join } = require('node:path');
const { chromium } = require(process.env.MEMORY_TEST_PLAYWRIGHT || 'playwright');
const env = process.env;

async function enter(page, who) {
  await page.goto(env.MEMORY_DOCUMENT_BROWSER_ORIGIN);
  await page.getByLabel('访问令牌').fill(who);
  await page.getByRole('button', {name: '登录', exact: true}).click();
  await page.getByRole('button', {name: '团队知识', exact: true}).click();
  await page.getByRole('button', {name: /Reimbursement handbook · operations/}).click();
}

async function run() {
  const output = env.MEMORY_DOCUMENT_BROWSER_OUTPUT;
  await mkdir(output, {recursive: true});
  const browser = await chromium.launch({executablePath: env.MEMORY_TEST_CHROMIUM || undefined});
  try {
    for (const width of [1366, 390]) {
      const options = {viewport: {width, height: 840}};
      const reader = await browser.newPage(options);
      const reviewer = await browser.newPage(options);
      try {
        await enter(reader, env.MEMORY_DOCUMENT_BROWSER_READER);
        await reader.getByLabel('查询问题').fill('reimbursement');
        await reader.getByRole('button', {name: '搜索团队知识', exact: true}).press('Enter');
        const answer = reader.locator('.knowledge-card').filter({hasText: 'reimbursement'});
        await answer.getByText('引用原文有变更 · 待复核', {exact: true}).waitFor();
        await answer.getByRole('button', {name: '定位原文 · docs/policy.md', exact: true}).press('Enter');
        await answer.locator('blockquote').filter({hasText: '100 dollars'}).waitFor();
        const reference = await answer.getByText(/第 3–3 行/).innerText();
        assert.ok(reference.includes(env.MEMORY_DOCUMENT_BROWSER_REVISION));
        assert.ok(await reader.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
        await answer.screenshot({path: join(output, 'citation-' + width + '.png')});

        await enter(reviewer, env.MEMORY_DOCUMENT_BROWSER_REVIEWER);
        await reviewer.getByRole('button', {name: '查看来源变更队列', exact: true}).click();
        await reviewer.getByRole('button', {name: /待复核 · 原文改版/}).click();
        const comparison = reviewer.locator('.document-compare');
        await comparison.getByText('新版本段落', {exact: true}).waitFor();
        assert.equal(await comparison.locator('blockquote').filter({hasText: '80 dollars'}).count(), 1);
        assert.equal(await comparison.locator('blockquote').filter({hasText: '100 dollars'}).count(), 2);
        assert.ok(await reviewer.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
        await comparison.screenshot({path: join(output, 'review-' + width + '.png')});
      } finally {
        await reader.close();
        await reviewer.close();
      }
    }
    process.stdout.write('Chrome 1366 and 390 px: authorized citation with commit/line, review status, and 100 / 80 / 100 evidence\n');
  } finally {
    await browser.close();
  }
}

run().catch(error => { process.stderr.write(error.message + '\n'); process.exitCode = 1; });
