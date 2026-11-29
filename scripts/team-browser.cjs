'use strict';

const assert = require('node:assert/strict');
const { join } = require('node:path');
const { chromium } = require(process.env.MEMORY_TEST_PLAYWRIGHT || 'playwright');
const env = process.env;

async function enter(page, token) {
  await page.goto(env.MEMORY_BROWSER_ORIGIN);
  await openTeamSpace(page, token);
}

async function openTeamSpace(page, token) {
  await page.getByLabel('访问令牌').fill(token);
  await page.getByRole('button', { name: '登录', exact: true }).click();
  await page.getByRole('button', { name: '团队知识', exact: true }).click();
  await page.getByRole('button', { name: /Shop floor · operations/ }).click();
}

async function claim(page) {
  await page.getByLabel('知识编号', {exact: true}).fill(env.MEMORY_BROWSER_CLAIM);
  await page.getByRole('button', {name: '读取结论与逐句出处', exact: true}).press('Enter');
}

async function search(page) {
  await page.getByLabel('查询问题').fill('Starlight crates');
  await page.getByRole('button', {name: '搜索团队知识', exact: true}).press('Enter');
}

async function tabTo(page, control) {
  await control.waitFor();
  for (let step = 0; step < 32; step++) {
    if (await control.evaluate(node => node === document.activeElement)) return;
    await page.keyboard.press('Tab');
  }
  assert.fail(`Tab did not reach ${await control.textContent()}`);
}

async function openEvidence(page, card) {
  const sourceControl = card.getByRole('button', {name: '查看原文 · 授权 v1', exact: true});
  await tabTo(page, sourceControl);
  await page.keyboard.press('Enter');
  await page.waitForFunction(() => document.activeElement.textContent === '获准原文 · 授权 v1');
  await card.locator('blockquote').filter({hasText: 'north loading bay'}).waitFor();
}

async function returnToSentence(page, card) {
  await tabTo(page, card.getByRole('button', {name: '返回当前段落', exact: true}));
  await page.keyboard.press('Enter');
  await page.waitForFunction(() => document.activeElement.textContent === '查看原文 · 授权 v1');
}

async function readShare(browser, width, expectedStatus) {
  const page = await browser.newPage({viewport: {width, height: 845}});
  try {
    const received = page.waitForResponse(response => new URL(response.url()).pathname === '/api/shared');
    await page.goto(new URL('/share#' + env.MEMORY_BROWSER_SHARE, env.MEMORY_BROWSER_ORIGIN).href);
    const response = await received;
    assert.equal(response.status(), expectedStatus);
    assert.equal(new URL(page.url()).hash, '');
    assert.equal(response.request().headers().authorization, undefined);
    const shared = page.locator('#shared');
    if (expectedStatus === 200) {
      await shared.getByRole('heading', {name: 'warehouse', exact: true}).waitFor();
      await shared.getByText('Starlight crates are inspected in the north loading bay', {exact: true}).waitFor();
    } else {
      await shared.getByText('记录当前不可用', {exact: true}).waitFor();
      assert.equal(await shared.getByText('Starlight crates', {exact: false}).count(), 0);
      const layout = width === 390 ? 'mobile' : 'desktop';
      if (env.MEMORY_BROWSER_EVIDENCE) await shared.screenshot({path: join(env.MEMORY_BROWSER_EVIDENCE, `old-share-${layout}.png`)});
    }
  } finally {
    await page.context().close();
  }
}

async function checkConsentCards(page) {
  await page.goto(env.MEMORY_BROWSER_ORIGIN);
  await page.getByLabel('访问令牌').fill(env.MEMORY_BROWSER_OWNER);
  await page.getByRole('button', {name: '登录', exact: true}).click();
  const consent = page.getByRole('button', {name: '用途授权', exact: true});
  const loaded = page.waitForResponse(response => new URL(response.url()).pathname === '/api/export');
  await consent.click();
  const snapshot = await (await loaded).json();
  assert.equal(snapshot.subject, 'taylor');
  const cards = page.locator('.consent-card');
  const expected = [
    ['assistant-a', 'consulting', '读'],
    ['assistant-b', 'analytics', '读、写、自动采信明确陈述、允许发送文本至服务配置的模型']
  ];
  const widths = [1280, 390, 320];
  for (const width of widths) {
    await page.setViewportSize({width, height: 845});
    for (const [app, purpose, scope] of expected) {
      const card = cards.filter({has: page.getByText(purpose, {exact: true})});
      await card.getByRole('heading', {name: app, exact: true}).waitFor();
      assert.deepEqual(await card.locator('dt').allTextContents(), ['主体', '用途', '范围', '有效至']);
      const values = await card.locator('dd').allTextContents();
      assert.deepEqual(values.slice(0, 3), [snapshot.subject, purpose, scope]);
      const saved = snapshot.consents.find(grant => grant.app === app && grant.purpose === purpose);
      assert.equal(await card.locator('time').getAttribute('datetime'), saved.expires);
      assert.ok(values[3].length > 0);
      assert.equal(await card.evaluate(node => node.scrollWidth <= node.clientWidth), true);
      if (env.MEMORY_BROWSER_EVIDENCE && width !== 320) {
        await card.screenshot({path: join(env.MEMORY_BROWSER_EVIDENCE, `consent-${purpose}-${width}.png`)});
      }
    }
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
  }
  await consent.focus();
  const revoke = page.getByRole('button', {name: '撤销 assistant-a 的 consulting 授权', exact: true});
  await tabTo(page, revoke);
  const refreshed = page.waitForResponse(response => new URL(response.url()).pathname === '/api/export');
  await page.keyboard.press('Enter');
  await revoke.waitFor({state: 'detached'});
  const response = await (await refreshed).json();
  const keys = grants => grants.map(grant => [grant.app, grant.purpose]);
  assert.deepEqual(keys(response.consents), keys(snapshot.consents).filter(
    ([app, purpose]) => app !== 'assistant-a' || purpose !== 'consulting'
  ));
  return {widths, scope_options: expected.map(([, purpose, scope]) => ({purpose, scope})), revoked: 'assistant-a / consulting'};
}

async function checkPersonalForget(page) {
  const headers = {Authorization: 'Bearer ' + env.MEMORY_BROWSER_OWNER};
  const endpoint = path => new URL('/api/' + path, env.MEMORY_BROWSER_ORIGIN).href;
  const source = await page.request.post(endpoint('source'), {headers, data: {
    subject: 'taylor', purpose: 'personal', session: 'rehearsal', external_id: 'forget-units',
    occurred: new Date(Date.now() - 10000).toISOString(), kind: 'user', statement: 'Remember my units as metric.'
  }});
  assert.equal(source.status(), 200);
  const candidate = (await source.json()).candidate;
  assert.ok(candidate);
  const approval = await page.request.post(endpoint('review'), {headers, data: {candidate, expected_version: 0, accept: true}});
  assert.equal(approval.status(), 200);
  const readSlots = async () => {
    const snapshot = await page.request.get(endpoint('export'), {headers});
    assert.equal(snapshot.status(), 200);
    return (await snapshot.json()).facts.map(item => item.slot).sort();
  };

  await page.setViewportSize({width: 390, height: 845});
  await page.getByRole('button', {name: '遗忘与撤回', exact: true}).click();
  const preview = page.getByRole('button', {name: '预览遗忘范围', exact: true});
  const confirm = page.getByRole('button', {name: '确认遗忘', exact: true});
  const slot = page.getByLabel('事实键', {exact: true});
  const all = page.getByLabel('全部个人记忆', {exact: true});
  const requests = [];
  const intercept = async route => {
    if (route.request().method() !== 'POST') return route.continue();
    const body = route.request().postDataJSON();
    const response = await route.fetch();
    assert.equal(response.status(), 200);
    requests.push({body, receipt: await response.json()});
    if (requests.length === 1) return route.abort();
    return route.fulfill({response});
  };
  await page.route('**/api/forget', intercept);
  await all.check();
  await preview.press('Enter');
  await page.getByText('taylor · 全部个人记忆', {exact: true}).waitFor();
  await page.getByText(/撤销应用授权/).waitFor();
  await all.uncheck();
  await confirm.waitFor({state: 'hidden'});
  await slot.fill('units');
  await preview.press('Enter');
  await page.getByText('taylor · 事实键 units', {exact: true}).waitFor();
  await page.getByText(/现有的分享链接会失效/).waitFor();
  await page.waitForFunction(() => document.activeElement.textContent === '确认遗忘');
  assert.deepEqual(await readSlots(), ['notifications', 'units']);
  assert.equal(requests.length, 0);
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
  if (env.MEMORY_BROWSER_EVIDENCE) {
    await page.locator('.forget-preview').screenshot({path: join(env.MEMORY_BROWSER_EVIDENCE, 'personal-forget-preview-390.png')});
  }
  await page.keyboard.press('Enter');
  await page.locator('#notice[data-error]').waitFor();
  assert.equal(requests.length, 1);
  assert.deepEqual(await readSlots(), ['notifications']);
  await confirm.press('Enter');
  const status = page.locator('.forget-result');
  await status.getByText(/^已处理 · 遗忘水位 \d+$/).waitFor();
  assert.equal(requests.length, 2);
  assert.equal(requests[0].body.slot, 'units');
  assert.equal(requests[0].body.all, false);
  assert.deepEqual(requests[1], requests[0]);
  const {id, watermark} = requests[0].receipt;
  assert.equal(await page.getByLabel('操作编号', {exact: true}).inputValue(), id);
  const other = await page.request.get(endpoint('forget?id=' + id), {headers: {Authorization: 'Bearer ' + env.MEMORY_BROWSER_AUTHOR}});
  assert.equal(other.status(), 404);
  if (env.MEMORY_BROWSER_EVIDENCE) {
    await status.screenshot({path: join(env.MEMORY_BROWSER_EVIDENCE, 'personal-forget-applied-390.png')});
  }
  await page.unroute('**/api/forget', intercept);
  return {width: 390, preview_post_count: 0, retry_same_receipt: true, watermark, other_owner_status: other.status(), retained_slots: await readSlots()};
}

async function checkNomination(page) {
  await page.setViewportSize({width: 390, height: 845});
  await enter(page, env.MEMORY_BROWSER_AUTHOR);
  const prefix = '保留在个人空间。';
  const excerpt = 'Wrap sealed totes before loading.';
  const statement = prefix + excerpt + '留作个人记录。';
  await page.getByLabel('本人经验原文').fill(statement);
  const personal = page.locator('section').filter({has: page.getByRole('heading', {name: '登记个人证据', exact: true})}).last();
  const sourceResponse = page.waitForResponse(response => new URL(response.url()).pathname === '/api/source');
  await personal.getByRole('button', {name: '提交', exact: true}).press('Enter');
  const registered = await sourceResponse;
  assert.equal(registered.status(), 200);
  const {source} = await registered.json();
  await page.waitForFunction(id => document.querySelector('input[name="source"]').value === id, source);
  const {subject, session, external_id} = registered.request().postDataJSON();
  const locationText = `应用 ${subject} · 会话 ${session} · 段落 ${external_id}`;
  const location = page.locator('section').filter({has: page.getByRole('heading', {name: '按会话和段落查找原文', exact: true})}).last();
  for (const width of [1280, 390]) {
    await page.setViewportSize({width, height: 845});
    await location.getByLabel('原文会话标识').fill(session);
    await location.getByLabel('原文段落编号').fill(external_id);
    await location.getByRole('button', {name: '查找原文', exact: true}).press('Enter');
    await location.getByText(locationText, {exact: true}).waitFor();
    assert.equal(await location.locator('blockquote').textContent(), statement);
    if (env.MEMORY_BROWSER_EVIDENCE) await location.screenshot({path: join(env.MEMORY_BROWSER_EVIDENCE, `source-location-${width}.png`)});
  }
  await page.getByLabel('个人来源摘要').fill('');
  await location.getByRole('button', {name: '选择这个段落'}).press('Enter');
  await page.waitForFunction(id => document.querySelector('input[name="source"]').value === id, source);

  const from = Buffer.byteLength(prefix);
  const to = from + Buffer.byteLength(excerpt);
  await page.getByLabel('起始字节').fill(String(from));
  await page.getByLabel('结束字节').fill(String(to));
  const preview = page.getByRole('button', {name: '预览共享的文字', exact: true});
  const confirm = page.getByRole('button', {name: '确认提交已预览的提名', exact: true});
  const path = '/api/team-spaces/shop-floor/nominations';
  let submitRequests = 0;
  const countSubmit = request => { if (request.method() === 'POST' && new URL(request.url()).pathname === path) submitRequests++; };
  page.on('request', countSubmit);
  await preview.press('Enter');
  await page.getByText('本地模型不可使用这段文字。', {exact: true}).waitFor();
  await page.getByLabel('此片段可供本地模型使用').check();
  await confirm.waitFor({state: 'hidden'});

  const previewResponse = page.waitForResponse(response => new URL(response.url()).pathname === path + '/preview');
  await preview.press('Enter');
  const checked = await previewResponse;
  assert.equal(checked.status(), 200);
  const previewed = await checked.json();
  assert.equal(previewed.source, source);
  assert.deepEqual(previewed.source_position, {app: subject, session, external_id});
  assert.deepEqual([previewed.excerpt, previewed.start, previewed.end, previewed.purpose, previewed.grant_rev, previewed.allow_model],
    [excerpt, from, to, 'operations', 1, true]);
  assert.equal(previewed.nomination_id, '');
  await page.waitForFunction(() => document.activeElement.textContent === '即将共享的片段');
  const quote = page.locator('blockquote').filter({hasText: excerpt});
  assert.equal(await quote.textContent(), excerpt);
  const details = quote.locator('..');
  await details.getByText(locationText, {exact: true}).waitFor();
  assert.equal(await details.locator('time').getAttribute('datetime'), previewed.expires_at);
  await details.getByText('允许本地模型使用这段文字。', {exact: true}).waitFor();
  assert.equal(submitRequests, 0);
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
  if (env.MEMORY_BROWSER_EVIDENCE) await details.screenshot({path: join(env.MEMORY_BROWSER_EVIDENCE, 'nomination-preview-390.png')});

  const saveResponse = page.waitForResponse(response => new URL(response.url()).pathname === path);
  await tabTo(page, confirm);
  await page.keyboard.press('Enter');
  const committed = await saveResponse;
  assert.equal(committed.status(), 200);
  const saved = await committed.json();
  assert.match(saved.nomination_id, /^[a-f0-9]{32}$/);
  assert.deepEqual({...saved, nomination_id: ''}, previewed);
  await details.getByRole('heading', {name: '提名已提交 · ' + saved.nomination_id, exact: true}).waitFor();
  assert.equal(submitRequests, 1);
  page.off('request', countSubmit);
  if (env.MEMORY_BROWSER_EVIDENCE) await details.screenshot({path: join(env.MEMORY_BROWSER_EVIDENCE, 'nomination-saved-390.png')});

  await page.getByLabel('提名编号', {exact: true}).fill(saved.nomination_id);
  await page.getByRole('button', {name: '预览影响条数', exact: true}).press('Enter');
  await page.getByText(/影响 0 条知识/).waitFor();
  const withdrawalResponse = page.waitForResponse(response => new URL(response.url()).pathname === `/api/team-nominations/${saved.nomination_id}/withdraw`);
  await page.getByRole('button', {name: '撤回已预览的提名', exact: true}).press('Enter');
  const withdrawal = await withdrawalResponse;
  assert.equal(withdrawal.status(), 200);
  const receipt = await withdrawal.json();
  await page.getByText(`撤回水位 ${receipt.watermark} · 索引已追上`, {exact: true}).waitFor();
  return {width: 390, byte_range: [from, to], grant_rev: saved.grant_rev, expires_at: saved.expires_at,
    nomination_id: saved.nomination_id, withdrawal_watermark: receipt.watermark};
}

async function checkQualityQueue(page) {
  const ids = JSON.parse(env.MEMORY_BROWSER_QUALITY);
  await enter(page, env.MEMORY_BROWSER_OWNER);
  const route = '/api/team-spaces/shop-floor/evaluations';
  const maintenance = page.getByRole('heading', {name: '检索质量与索引', exact: true}).locator('..');
  const summary = maintenance.getByRole('region', {name: '评测回执'});
  await maintenance.getByLabel('问题集（JSON）').fill(JSON.stringify(ids.cases));
  const submitted = page.waitForResponse(response => new URL(response.url()).pathname === route && response.request().method() === 'POST');
  await maintenance.getByRole('button', {name: '运行冻结问题集', exact: true}).press('Enter');
  const response = await submitted;
  assert.equal(response.status(), 200);
  const report = await response.json();
  assert.equal(report.freshness.expired_versions, 1);
  assert.ok(report.freshness.tracked_versions > 1);
  for (const mode of Object.keys(report.summary)) {
    assert.deepEqual(report.summary[mode].citation_check, {checked: 2, passed: 1});
    assert.deepEqual(report.summary[mode].isolation_check, {checked: 1, passed: 1});
    assert.equal(report.summary[mode].leaks, 0);
  }
  await summary.getByText(`评测编号 · ${report.evaluation_id}`, {exact: true}).waitFor();
  const queue = page.getByRole('heading', { name: '知识版本与评审', exact: true }).locator('..');
  const load = queue.getByRole('button', { name: '读取质量评审队列', exact: true });
  for (const width of [1280, 390]) {
    await page.setViewportSize({width, height: 845});
    const prior = await summary.getByRole('heading', {name: '评测回执', exact: true}).elementHandle();
    const restored = page.waitForResponse(response => new URL(response.url()).pathname === `${route}/${report.evaluation_id}`);
    await maintenance.getByRole('button', {name: '读取已保存的评测', exact: true}).press('Enter');
    assert.deepEqual(await (await restored).json(), report);
    await page.waitForFunction(node => !node.isConnected, prior);
    await summary.getByText(new RegExp(`陈旧率 · .*1 / ${report.freshness.tracked_versions} 个版本`)).waitFor();
    for (const mode of ['关键词检索', '混合检索']) {
      const section = summary.getByRole('heading', {name: mode, exact: true}).locator('..');
      await section.getByText('预期引用 · 1 / 2 通过', {exact: true}).waitFor();
      await section.getByText('隔离样例 · 1 / 1 通过', {exact: true}).waitFor();
      await section.locator('summary').press('Enter');
      await section.getByText('incorrect-citation · 未命中预期引用', {exact: true}).waitFor();
      await section.getByText('withdrawn-source · 隔离通过', {exact: true}).waitFor();
    }
    if (width === 390 && env.MEMORY_BROWSER_EVIDENCE) {
      await summary.screenshot({path: join(env.MEMORY_BROWSER_EVIDENCE, 'evaluation-390.png')});
    }
    await load.press('Enter');
    const groups = [
      ['来源已撤回', 'quality-lost', ids.lost],
      ['证据已过期', 'quality-expired', ids.expired],
    ];
    for (const [reason, topic, id] of groups) {
      const group = queue.getByRole('heading', { name: reason, exact: true }).locator('..');
      const open = group.getByRole('button', { name: topic, exact: true });
      await tabTo(page, open);
      await page.keyboard.press('Enter');
      const card = queue.locator('.knowledge-card');
      await card.getByText('版本 1 · ' + id, { exact: true }).waitFor();
      await card.getByText(reason, { exact: true }).waitFor();
      assert.equal(await card.locator('blockquote').count(), 0);
      assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
      if (topic === 'quality-lost') {
        const back = card.getByRole('button', { name: '返回队列中的当前条目', exact: true });
        await tabTo(page, back);
        await page.keyboard.press('Enter');
        assert.ok(await open.evaluate(node => node === document.activeElement));
      }
    }
    if (width === 390) {
      await queue.getByLabel('审核人标识').fill('jamie');
      await queue.getByRole('button', { name: '保存复查负责人', exact: true }).press('Enter');
      await queue.getByText('已分派给 jamie', { exact: true }).waitFor();
      await queue.getByText(/复查负责人 jamie/).waitFor();
      if (env.MEMORY_BROWSER_EVIDENCE) await queue.screenshot({path: join(env.MEMORY_BROWSER_EVIDENCE, 'quality-390.png')});
      await queue.getByRole('button', { name: '基于此版本拟稿', exact: true }).press('Enter');
      assert.equal(await page.getByLabel('上一版本编号').inputValue(), ids.expired);
      assert.equal(await page.getByLabel('主题标识').inputValue(), 'quality-expired');
      assert.equal(await page.getByLabel('草案句子（JSON）').inputValue(), '[]');
    }
  }
  return { claim_ids: {lost: ids.lost, expired: ids.expired}, widths: [1280, 390], reindexed: true, assignment: 'jamie',
    revision_draft: true, evaluation_id: report.evaluation_id, freshness: report.freshness, summary: report.summary };
}

async function checkTeamMembership(page) {
  await enter(page, env.MEMORY_BROWSER_OWNER);
  const endpoint = '/api/team-spaces/shop-floor/membership';
  const find = path => response => new URL(response.url()).pathname === path;
  const panel = page.getByRole('heading', {name: '成员与导出权限', exact: true}).locator('..');
  const listing = page.waitForResponse(find(endpoint));
  await panel.getByRole('button', {name: '读取成员授权', exact: true}).press('Enter');
  const before = await (await listing).json();
  const active = panel.getByRole('heading', {name: '持续有效', exact: true}).locator('..');
  const edit = active.getByRole('button', {name: '编辑 reader', exact: true});
  await edit.press('Enter');
  assert.equal(await panel.getByLabel('成员标识').inputValue(), 'reader');
  assert.equal(await panel.getByLabel('职责').inputValue(), 'reader');
  await panel.getByLabel('职责').selectOption('reviewer');
  const deadline = new Date(Math.ceil(Date.now() / 60000) * 60000 + 50 * 60000);
  const local = new Date(deadline.getTime() - deadline.getTimezoneOffset() * 60000).toISOString().slice(0, 16);
  await panel.getByLabel('授权截止时间').fill(local);
  const preview = page.waitForResponse(find(endpoint + '/preview'));
  await tabTo(page, panel.getByRole('button', {name: '预览导出范围', exact: true}));
  await page.keyboard.press('Enter');
  const draft = await (await preview).json();
  assert.equal(draft.space_id, 'shop-floor');
  assert.equal(draft.role, 'reviewer');
  assert.equal(draft.policy_rev, before.policy_rev);
  assert.equal(Date.parse(draft.expires_at), deadline.getTime());
  const previewCard = panel.locator('.membership-preview');
  const previewHeading = previewCard.getByRole('heading', {name: '拟授予的权限', exact: true});
  await previewHeading.waitFor();
  assert.equal(await previewHeading.evaluate(node => document.activeElement === node), true);
  await previewCard.getByText('当前用途内获准读取的已发布知识及其可引用片段', {exact: true}).waitFor();
  for (const width of [1280, 390]) {
    await page.setViewportSize({width, height: 845});
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    if (env.MEMORY_BROWSER_EVIDENCE) await previewCard.screenshot({path: join(env.MEMORY_BROWSER_EVIDENCE, `membership-preview-${width}.png`)});
  }
  const saved = page.waitForResponse(response => find(endpoint)(response) && response.request().method() === 'PUT');
  const readback = page.waitForResponse(response => find(endpoint)(response) && response.request().method() === 'GET');
  await tabTo(page, panel.getByRole('button', {name: '保存已预览的授权', exact: true}));
  await page.keyboard.press('Enter');
  const result = await (await saved).json();
  const current = await (await readback).json();
  assert.equal(result.policy_rev, before.policy_rev + 1);
  assert.equal(current.policy_rev, result.policy_rev);
  const row = current.members.find(member => member.actor === 'reader');
  assert.equal(row.status, 'active');
  assert.equal(row.role, 'reviewer');
  assert.equal(row.expires_at, result.expires_at);
  const dated = panel.getByRole('heading', {name: '设有截止时间', exact: true}).locator('..');
  await dated.getByRole('button', {name: '编辑 reader', exact: true}).waitFor();
  assert.equal(await dated.locator('time').getAttribute('datetime'), result.expires_at);
  return {space_id: result.space_id, purpose: result.purpose, before: before.policy_rev,
    policy_rev: result.policy_rev, actor: row.actor, role: row.role, expires_at: row.expires_at, widths: [1280, 390]};
}

async function run() {
  const browser = await chromium.launch({ executablePath: process.env.MEMORY_TEST_CHROME, headless: true });
  try {
    const page = await browser.newPage({viewport: {width: 1280, height: 845}});
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    if (env.MEMORY_BROWSER_QUALITY) {
      const result = await checkQualityQueue(page);
      assert.deepEqual(errors, []);
      process.stdout.write(JSON.stringify(result));
      return;
    }
    if (env.MEMORY_BROWSER_WITHDRAWAL) {
      await enter(page, env.MEMORY_BROWSER_READER);
      for (const width of [1280, 390]) {
        await page.setViewportSize({width, height: 845});
        await claim(page);
        await page.getByText('当前条件下无法访问原结论与证据。', {exact: true}).waitFor();
        await search(page);
        await page.getByText('没有可用的已审核知识。', {exact: true}).waitFor();
        assert.equal(await page.getByText('north loading bay', {exact: false}).count(), 0);
        await readShare(browser, width, 404);
      }
      await enter(page, env.MEMORY_BROWSER_AUTHOR);
      await page.getByLabel('撤回操作编号', {exact: true}).fill(env.MEMORY_BROWSER_WITHDRAWAL);
      await page.getByRole('button', {name: '读取撤回回执', exact: true}).press('Enter');
      await page.getByText(/撤回水位 \d+ · 索引待更新/).waitFor();
      await page.getByText(/已影响 1 条知识/).waitFor();
      assert.deepEqual(errors, []);
      process.stdout.write(JSON.stringify({ checks: ['historical-claim-redacted', 'search-hides-withdrawn-source', 'owner-index-watermark', 'anonymous-old-share-404'], widths: [1280, 390] }));
      return;
    }

    const consent = await checkConsentCards(page);
    const personalForget = await checkPersonalForget(page);
    const nomination = await checkNomination(page);
    await page.setViewportSize({width: 1280, height: 845});
    for (const token of [env.MEMORY_BROWSER_REVIEWER, env.MEMORY_BROWSER_OWNER]) {
      await enter(page, token);
      await claim(page);
      const detail = page.locator('.knowledge-sentence');
      await detail.locator('blockquote').waitFor();
      assert.equal(await detail.evaluate(node => getComputedStyle(node).gridTemplateColumns.split(' ').length), 2);
      await openEvidence(page, detail);
      await returnToSentence(page, detail);
      await page.getByLabel('审核理由').fill('Compared with the nominated evidence');
      await tabTo(page, page.getByRole('button', {name: '提交审核决定', exact: true}));
      await page.keyboard.press('Enter');
      const name = token === env.MEMORY_BROWSER_REVIEWER ? 'jamie' : 'taylor';
      await page.getByText(name + ' · 同意发布', {exact: true}).waitFor();
    }
    assert.equal(await page.locator('.knowledge-votes time').count(), 2);
    await page.getByRole('heading', { name: '检索质量与索引', exact: true }).waitFor();
    if (env.MEMORY_BROWSER_EVIDENCE) {
      await page.locator('.knowledge-card').screenshot({path: join(env.MEMORY_BROWSER_EVIDENCE, 'review-desktop.png')});
    }
    await enter(page, env.MEMORY_BROWSER_READER);
    const result = page.getByRole('heading', { name: 'Starlight crates are inspected in the north loading bay.' });
    const readerCard = page.locator('.knowledge-card');
    for (const width of [1280, 768, 390, 320]) {
      await page.setViewportSize({width, height: 845});
      await search(page);
      await result.waitFor();
      assert.equal(await readerCard.locator('blockquote').count(), 0);
      assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), `overflow at ${width}`);
      await openEvidence(page, readerCard);
      if (env.MEMORY_BROWSER_EVIDENCE && (width === 1280 || width === 390)) {
        const layout = width === 390 ? 'mobile' : 'desktop';
        await readerCard.screenshot({path: join(env.MEMORY_BROWSER_EVIDENCE, `reader-${layout}.png`)});
      }
      await returnToSentence(page, readerCard);
    }
    assert.equal(await page.getByRole('heading', { name: '提交带引证的知识草案' }).count(), 0);
    const exportResponse = page.waitForResponse(r => r.url().endsWith('/team-spaces/shop-floor/export'));
    const download = page.waitForEvent('download');
    await page.getByRole('button', { name: '按当前权限下载搜索结果' }).click();
    const response = await exportResponse;
    assert.equal(response.status(), 200);
    assert.equal((await response.json()).hits[0].claim_id, env.MEMORY_BROWSER_CLAIM);
    assert.equal((await download).suggestedFilename(), 'shop-floor-knowledge.json');

    await page.getByRole('button', {name: /Returns · triage/}).press('Enter');
    assert.equal(await result.count(), 0);
    await search(page);
    await page.getByText('没有可用的已审核知识。', {exact: true}).waitFor();
    assert.equal(await page.getByRole('button', {name: '按当前权限下载搜索结果'}).count(), 0);
    const membership = await checkTeamMembership(page);
    await enter(page, env.MEMORY_BROWSER_AUTHOR);
    await page.getByLabel('提名编号', {exact: true}).fill(env.MEMORY_BROWSER_NOMINATION);
    await page.getByRole('button', {name: '预览影响条数', exact: true}).press('Enter');
    await page.getByText(env.MEMORY_BROWSER_CLAIM, {exact: true}).waitFor();
    for (const width of [1280, 390]) await readShare(browser, width, 200);
    if (env.V3_QA_DIR && env.MEMORY_BROWSER_EVIDENCE) {
      const {checkWorkbench} = require(join(env.V3_QA_DIR, 'workbench-qa.cjs'));
      const searchForm = 'form:has([name=query])';
      await checkWorkbench(chromium, browser, {
        project: 'agent-memory', target: env.MEMORY_BROWSER_ORIGIN,
        output: join(env.MEMORY_BROWSER_EVIDENCE, 'workbench'), executablePath: env.MEMORY_TEST_CHROME,
        content: searchForm, control: `${searchForm} > button`, coldSelector: '.knowledge-card h3',
        prepare: async page => {
          await openTeamSpace(page, env.MEMORY_BROWSER_READER);
          await search(page);
          await page.getByRole('heading', {name: 'Starlight crates are inspected in the north loading bay.'}).scrollIntoViewIfNeeded();
        },
        milestones: ['navigation', 'reader authentication', 'team and purpose selected', 'authorized search result visible'],
        loadedTabs: {
          prepare: async page => {
            await openTeamSpace(page, env.MEMORY_BROWSER_READER);
            await page.locator('#nav [data-section="audit"]').click();
            await page.locator('#nav [data-section="audit"][aria-current="true"]').waitFor();
          },
          switches: [{
            label: '团队知识 → 操作审计 · 选中反馈',
            control: '#nav [data-section="audit"]',
            feedback: '#nav [data-section="audit"][aria-current="true"]',
            prepare: async page => {
              await page.locator('#nav [data-section="team"]').click();
              await page.getByRole('button', {name: /Shop floor · operations/}).waitFor();
            },
          }],
        },
      });
    }
    assert.deepEqual(errors, []);
    process.stdout.write(JSON.stringify({ chromium: browser.version(), checks: [
      'search-current-scope', 'switch-purpose-clears-previous-evidence', 'sentence-and-quote', 'policy-export', 'reader-has-no-draft-form',
      'keyboard-votes-with-two-accounts', 'timestamped-reviewer-receipts', 'withdrawal-impact-by-claim', 'maintenance-console', 'anonymous-share-before-withdrawal'
    ], mobile_widths: [768, 390, 320], consent, personal_forget: personalForget, nomination, membership }));
  } finally {
    await browser.close();
  }
}

run().catch(error => {
  console.error(error.message);
  process.exitCode = 1;
});
