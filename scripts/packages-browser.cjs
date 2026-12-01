'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const f = JSON.parse(fs.readFileSync(0, 'utf8'));
const { chromium } = require(f.playwright || 'playwright');

async function main() {
  const browser = await chromium.launch({executablePath: f.chrome, headless: true});
  try {
    async function session(width, space, token) {
      const context = await browser.newContext({viewport: {width,height: 900}});
      const page = await context.newPage();
      page.setDefaultTimeout(8000);
      await page.goto(f.origin + '/knowledge-packages');
      await page.locator('#session [name=space]').fill(space);
      await page.locator('#session [name=token]').fill(token);
      await refresh(page);
      return page;
    }
    async function submit(page, action, endpoint) {
      const response = page.waitForResponse(r => new URL(r.url()).pathname.endsWith(endpoint));
      await action.click();
      const r = await response;
      assert.equal(r.ok(), true, endpoint + ' returned ' + r.status());
      return r.json();
    }
    async function refresh(page) {
      await submit(page,page.locator('#session button'),'/subscriptions');
      await page.locator('#status').filter({hasText:'空间已连接。'}).waitFor();
    }
    const hq = await session(1440,'hq',f.hq);
    const north = await session(390,'north',f.north);
    const review = await session(390,'north',f.reviewer);
    const card = p => p.locator('#inbox article').filter({hasText:'hq/ui-policy'});
    await hq.getByText('来源转授与发布',{exact:true}).click();
    const form = hq.locator('#publish');
    await form.locator('[name=id]').fill('ui-policy');
    await form.locator('[name=audience]').fill('north');
    async function publish(version,items) {
      await form.locator('[name=expected]').fill(String(version-1));
      await form.locator('textarea').fill(items);
      await submit(hq,form.locator('button'),'/preview');
      await submit(hq,hq.locator('#preview button'),'/publish');
      await hq.locator('#status').filter({hasText:'已发布 v'+version}).waitFor();
    }
    await publish(1,'expense='+f.claim);
    await north.getByText('申请订阅',{exact:true}).click();
    const request = north.locator('#request');
    for (const [name,value] of Object.entries({publisher:'hq',package:'ui-policy',items:'expense',until:f.until})) {
      await request.locator('[name='+name+']').fill(value);
    }
    await submit(north,request.locator('button'),'/subscriptions');
    await card(north).filter({hasText:'待发布方确认'}).waitFor();
    const listing = hq.locator('#catalog article').filter({hasText:'hq / ui-policy'});
    await submit(hq,listing.getByText('查看覆盖'),'/coverage');
    await submit(hq,listing.getByText('确认订阅'),'/confirm');
    await refresh(north);
    async function sync() {
      await submit(north,card(north).getByText('同步授权与水位'),'/sync');
      await north.locator('#status').filter({hasText:'水位已同步。'}).waitFor();
    }
    await sync();
    async function query(page,mode='search') {
      const q = page.locator('#search');
      await q.locator('[name=query]').fill('reimbursement');
      await q.locator('[name=region]').fill('north');
      await q.locator('select').selectOption(mode);
      const response = await submit(page,q.locator('button'),'/'+mode);
      return response.hits || [];
    }
    for (const p of [hq,north]) {
      const hits = await query(p);
      assert(hits.some(h=>h.citations.some(c=>c.document?.revision===f.revision&&c.document.start_line===3)));
      await p.locator('#hits blockquote').filter({hasText:f.revision}).first().waitFor();
    }
    const note = card(north);
    await note.locator('summary').click();
    for (const [name,value] of Object.entries({item:'expense',basis:f.basis,region:'north',question:'Private mileage question in North',until:new Date(Date.parse(f.until)-60000).toISOString()})) {
      await note.locator('[name='+name+']').fill(value);
    }
    await submit(north,note.getByText('提交复核'),'/explain');
    await refresh(review);
    await submit(review,card(review).getByText('批准地区解释'),'/review');
    let hits = await query(north);
    const regional = hits.filter(h=>h.package_origin?.package==='ui-policy');
    assert.equal(regional.length,2);
    assert(regional.some(h=>h.package_origin.region==='north'&&h.sentences[0].includes('60')));
    assert.equal((await query(north,'context')).length,0);
    await publish(2,'expense='+f.replacement);
    await sync();
    hits = await query(north);
    assert.equal(hits.length,1);
    assert.equal(hits[0].package_origin.version,2);
    assert(hits[0].sentences[0].includes('50'));
    await card(north).getByText(/review-required/).waitFor();
    await publish(3,'');
    await sync();
    assert.equal((await query(north)).length,0);
    const coverage = await submit(hq,listing.getByText('查看覆盖'),'/coverage');
    assert.equal(coverage.subscribers[0].watermark,3);
    assert(!JSON.stringify(coverage).includes('Private mileage'));
    for (const p of [north,hq]) assert(await p.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
    console.log('MEM5-07 Chromium 1440/390: bilateral subscription, Git line 3, local 60 approved by another session, context 0, revision 50 invalidates local basis, withdrawal 0, watermark 3.');
  } finally {await browser.close();}
}
main().catch(e=>{console.error(e);process.exitCode=1;});
