'use strict';

const get = selector => document.querySelector(selector);
const session = { token: '', who: null, section: '', generation: 0 };
const personalLinks = new Map();
const labels = { 'invalid-input':'请核对字段与格式', 'access-denied':'授权不足或已到期', missing:'记录当前不可用',
  conflict:'当前版本发生变化或请求有冲突', forgotten:'来源已被遗忘水位拦截', 'recovery-required':'服务需要先完成恢复检查',
  'model-unavailable':'模型暂时无法提供有效输出', internal:'服务处理失败' };
let noticeTimer;

function el(tag, content, css) {
  const node = document.createElement(tag);
  if (content !== undefined) node.textContent = content;
  if (css) node.className = css;
  return node;
}

async function api(path, body, method = body === undefined ? 'GET' : 'POST', additional = {}) {
  const headers = { ...additional };
  if (session.token) headers.Authorization = 'Bearer ' + session.token;
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  const response = await fetch('/api/' + path, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
  const decoded = await response.json();
  if (!response.ok) {
    if (decoded.conflict_id) throw new Error('来源编号已被使用，冲突回执 #' + decoded.conflict_id);
    if (decoded.job_id) throw new Error('模型处理失败，任务编号 ' + decoded.job_id);
    const error = new Error((labels[decoded.error] || '请求失败') + (decoded.field ? ' · ' + decoded.field : ''));
    error.status = response.status;
    error.payload = decoded;
    throw error;
  }
  return decoded;
}

function notify(message, error = false) {
  const target = get('#notice');
  if (!target) return;
  target.textContent = message;
  target.toggleAttribute('data-error', error);
  clearTimeout(noticeTimer);
  noticeTimer = setTimeout(() => { target.textContent = ''; }, 6500);
}

async function perform(button, action) {
  button.disabled = true;
  try { await action(); }
  catch (error) { notify(error.message, true); }
  finally { button.disabled = false; }
}

function button(title, action, plain = false) {
  const node = el('button', title, plain ? 'plain' : undefined);
  node.type = 'button';
  node.addEventListener('click', () => perform(node, action));
  return node;
}

function panel(title) {
  const node = el('section', undefined, 'panel');
  node.append(el('h2', title));
  return node;
}

function form(fields, title, run) {
  const node = el('form');
  for (const item of fields) {
    const [name, text, type = 'text', preset = '', optional = false] = item;
    const label = el('label', text, type === 'checkbox' ? 'choice' : undefined);
    const input = el(type === 'area' ? 'textarea' : 'input');
    input.name = name;
    if (type === 'checkbox') {
      input.type = type;
      input.defaultChecked = Boolean(preset);
      label.prepend(input);
    } else {
      if (type !== 'area') input.type = type;
      input.defaultValue = preset;
      input.required = !optional;
      label.append(input);
    }
    node.append(label);
  }
  const submit = el('button', title);
  node.append(submit);
  node.addEventListener('submit', event => {
    event.preventDefault();
    perform(submit, () => run(Object.fromEntries(new FormData(node))));
  });
  return node;
}

function showJSON(target, value) { target.textContent = JSON.stringify(value, null, 2); }
function key() { return crypto.randomUUID().toLowerCase(); }
function iso(value) { return new Date(value).toISOString(); }
function date(value) {
  const when = new Date(value);
  return new Date(when.getTime() - when.getTimezoneOffset() * 60000).toISOString().slice(0, 16);
}
function receipt(title, fields, action) {
  const node = panel(title);
  const output = el('pre');
  output.hidden = true;
  node.append(form(fields, '提交', async input => {
    const result = await action(input);
    showJSON(output, result);
    output.hidden = false;
  }), output);
  return node;
}

function sourcePositionText(source) {
  return `应用 ${source.app} · 会话 ${source.session} · 段落 ${source.external_id}`;
}

function renderSourceLocation(output, source, title) {
  const heading = el('h3', title);
  heading.tabIndex = -1;
  output.replaceChildren(heading, el('p', sourcePositionText(source)), el('blockquote', source.evidence));
  return heading;
}

function personalRecall() {
  const node = panel('查询记忆');
  const owner = session.who.role === 'owner';
  const result = el('div', undefined, 'recall-results');
  const status = el('p', undefined, 'hint');
  status.setAttribute('role', 'status');
  let revision = 0;
  const search = form([['subject', '用户标识', 'text', owner ? session.who.actor : ''], ['purpose', '用途', 'text', 'support'],
    ['slot', '事实键', 'text', '', true], ['query', '检索词', 'text', '', true],
    ['time', '历史时点（本地时间）', 'datetime-local', '', true]], '查询记忆', async values => {
    const request = ++revision;
    result.replaceChildren();
    status.textContent = '';
    const input = {subject: values.subject, purpose: values.purpose, slot: values.slot, query: values.query};
    if (values.time) input.as_of = iso(values.time);
    const facts = await api('recall', input).catch(error => {
      if (node.isConnected && request === revision) throw error;
    });
    if (!node.isConnected || request !== revision) return;
    status.textContent = facts.length ? `找到 ${facts.length} 条记忆` : '没有符合用途和当前授权的记忆。';
    result.replaceChildren(...facts.map(fact => {
      const card = el('article', undefined, 'recall-result');
      const label = `${fact.slot} · R${fact.version}`;
      card.setAttribute('aria-label', label);
      const reason = `用途 ${fact.purpose} · 授权与生效时段匹配` + (input.slot ? ' · 事实键匹配' : '') +
        (input.query ? ' · 检索词命中' : '');
      card.append(el('h3', label), el('p', fact.value), el('p', reason, 'hint'), el('p', sourcePositionText(fact.source)));
      if (fact.source.evidence) card.append(el('blockquote', fact.source.evidence));
      else card.append(el('p', '引用原文当前不可用。', 'hint'));
      return card;
    }));
  });
  search.addEventListener('input', () => {
    ++revision;
    result.replaceChildren();
    status.textContent = '';
  });
  node.append(search, status, result);
  return node;
}

function personalSourceLookup(select) {
  const node = panel('按会话和段落查找原文');
  const output = el('div');
  output.setAttribute('aria-live', 'polite');
  const fields = [['session', '原文会话标识'], ['external_id', '原文段落编号']];
  if (!select) fields.unshift(['app', '原文应用标识', 'text', session.who.actor]);
  let request = 0;
  const lookup = form(fields, '查找原文', async values => {
    const current = ++request;
    output.replaceChildren();
    const source = await api('source/locate', {app: session.who.actor, ...values});
    if (current !== request || !node.isConnected) return;
    const heading = renderSourceLocation(output, source, '原文段落');
    if (select) output.append(button('选择这个段落', () => {
      select(source);
      output.replaceChildren();
    }));
    heading.focus();
  });
  lookup.addEventListener('input', () => {
    request++;
    output.replaceChildren();
  });
  node.append(lookup, output);
  return node;
}

function personalForget(statusInput) {
  const node = panel('遗忘记忆');
  const preview = el('div', undefined, 'forget-preview');
  const scope = el('p');
  const effect = el('p');
  const result = el('p', undefined, 'forget-result');
  result.setAttribute('role', 'status');
  result.tabIndex = -1;
  preview.hidden = true;
  let pending;

  const input = form([['slot','事实键','text','',true],['all','全部个人记忆','checkbox']], '预览遗忘范围', values => {
    const slot = values.slot.trim();
    const all = values.all === 'on';
    if (all === Boolean(slot)) throw new Error('请输入一个事实键，或选择全部个人记忆。');
    if (slot && !/^[a-z0-9][a-z0-9_-]{0,47}$/.test(slot)) throw new Error('请核对事实键格式。');
    pending ??= { slot, all, key:key() };
    scope.textContent = session.who.actor + ' · ' + (all ? '全部个人记忆' : '事实键 ' + slot);
    effect.textContent = (all ? '移除当前与历史的个人事实和相关来源，撤销应用授权。' : '移除该事实键的当前事实、历史版本和相关来源。') +
      '本人现有的分享链接会失效，依赖这些来源的团队条目也会被撤回。';
    preview.hidden = false;
    result.textContent = '';
    confirm.focus();
  });
  input.addEventListener('input', () => {
    pending = undefined;
    preview.hidden = true;
  });

  const confirm = button('确认遗忘', async () => {
    if (!pending) return;
    const controls = Array.from(input.elements);
    controls.forEach(control => { control.disabled = true; });
    try {
      const receipt = await api('forget', pending);
      pending = undefined;
      preview.hidden = true;
      statusInput.value = receipt.id;
      result.textContent = '回执已收到，正在核对处理状态。';
      result.focus();
      try {
        const progress = await api('forget?id=' + encodeURIComponent(receipt.id));
        result.textContent = progress.status === 'applied'
          ? '已处理 · 遗忘水位 ' + progress.watermark
          : '处理状态 ' + progress.status;
      } catch {
        result.textContent = '回执已收到，暂时无法读取处理状态。可用操作编号重新查询。';
      }
    } finally {
      controls.forEach(control => { control.disabled = false; });
    }
  });
  preview.append(el('h3', '遗忘范围'), scope, effect, confirm);
  node.append(input, preview, result);
  return node;
}

const factVersion = fact => JSON.stringify([fact.slot, fact.purpose, fact.version]);

function personalFactCard(fact) {
  const version = 'R' + fact.version;
  const identity = factVersion(fact);
  const card = panel(fact.slot + ' · ' + version);
  card.append(el('p', fact.value), el('small', fact.purpose + ' · ' + sourcePositionText(fact.source)));
  if (fact.source.evidence) card.append(el('blockquote', fact.source.evidence));

  const links = el('div', undefined, 'fact-links');
  function showLink(share) {
    const row = el('div', undefined, 'fact-link');
    const field = el('input');
    field.value = location.origin + '/share#' + share.token;
    field.readOnly = true;
    field.setAttribute('aria-label', version + ' 分享链接');
    const state = el('small', version + ' · ' + new Date(share.expires).toLocaleString('zh-CN') + ' 到期');
    const revoke = button('撤回 ' + version + ' 链接', async () => {
      await api('share/revoke', { token:share.token, key:key() });
      personalLinks.get(identity)?.delete(share.token);
      state.textContent = version + ' 分享已撤回';
      if (document.activeElement === document.body && card.isConnected) openShare.focus();
      field.remove();
      revoke.remove();
      notify(state.textContent);
    }, true);
    row.append(state, field, revoke);
    links.append(row);
  }
  for (const share of personalLinks.get(identity)?.values() ?? []) {
    if (Date.parse(share.expires) > Date.now()) showLink(share);
  }

  const editor = form([['value', version + ' 的新内容', 'area', fact.value]], '保存纠正', async ({ value }) => {
    const updated = value.trim();
    if (updated === fact.value) {
      editor.hidden = true;
      correct.focus();
      return;
    }
    const result = await api('edit', {
      slot:fact.slot, value:updated, purpose:fact.purpose, key:key(), expected_version:fact.version,
    });
    personalLinks.delete(identity);
    if (card.isConnected) {
      await switchTo('facts');
      notify(version + ' 已纠正为 R' + result.version);
    }
  });
  const value = editor.querySelector('textarea');
  value.maxLength = 240;
  editor.hidden = true;
  const correct = button('纠正 ' + version, () => {
    editor.hidden = false;
    value.focus();
  });
  editor.append(button('取消纠正', () => {
    value.value = fact.value;
    editor.hidden = true;
    correct.focus();
  }, true));
  const openShare = button('分享 ' + version, async () => {
    const share = await api('share', {
      slot:fact.slot, purpose:fact.purpose, minutes:20, expected_version:fact.version,
    });
    if (!personalLinks.has(identity)) personalLinks.set(identity, new Map());
    personalLinks.get(identity).set(share.token, share);
    if (card.isConnected) showLink(share);
  }, true);
  const actions = el('div', undefined, 'actions');
  actions.append(correct, openShare);
  card.append(actions, editor, links);
  return card;
}

const sections = {
  facts: ['当前记忆', async target => {
    const data = await api('export');
    if (!target.isConnected) return;
    const bar = panel('我的资料');
    bar.append(button('下载 JSON', () => {
      const url = URL.createObjectURL(new Blob([JSON.stringify(data, null, 2)], { type:'application/json' }));
      const link = el('a');
      link.download = 'memory-export.json';
      link.href = url;
      link.click();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
    }));
    target.append(bar);
    const cards = el('div', undefined, 'grid');
    const active = new Set(data.facts.map(factVersion));
    for (const identity of personalLinks.keys()) if (!active.has(identity)) personalLinks.delete(identity);
    for (const fact of data.facts) cards.append(personalFactCard(fact));
    if (!data.facts.length) cards.append(el('p','当前没有已生效的记忆。','hint'));
    target.append(cards, personalSourceLookup());
  }],
  pending: ['候选审核', async target => {
    const rows = await api('pending');
    if (!target.isConnected) return;
    if (!rows.length) target.append(el('p','当前没有待审核候选。','hint'));
    const reported = el('div', undefined, 'candidate-list');
    const inferred = el('div', undefined, 'candidate-list');
    const selections = new Map();
    const entries = new Map();
    const summary = el('p');
    function reviewInput(item, accept) {
      return { candidate:item.id, expected_version:item.current_version, accept };
    }
    async function decideSelected(accept) {
      if (!selections.size || selections.size > 50) throw new Error('请选择 1 至 50 条候选');
      const results = await api('review/batch', [...selections.values()].map(item => reviewInput(item, accept)));
      let completed = 0;
      for (const result of results) {
        const entry = entries.get(result.candidate);
        if (result.error) {
          entry.message.textContent = labels[result.error] || '尚未处理';
        } else {
          entry.card.remove();
          selections.delete(result.candidate);
          completed++;
        }
      }
      summary.textContent = '已处理 ' + completed + ' 条，保留 ' + (results.length - completed) + ' 条待处理选项';
    }
    if (rows.length) {
      const batch = panel('批量裁决');
      batch.append(button('接受所选', () => decideSelected(true)), button('拒绝所选', () => decideSelected(false), true), summary);
      target.append(batch);
    }
    function evidence(title, value, source, at, atLabel) {
      const block = el('section', undefined, 'candidate-evidence');
      const when = el('time', new Date(at).toLocaleString());
      when.dateTime = at;
      const dateLine = el('p', atLabel + ' ');
      dateLine.append(when);
      block.append(el('h4', title), el('p', value), dateLine,
        el('p', sourcePositionText(source)));
      if (source.evidence) block.append(el('blockquote', source.evidence));
      return block;
    }
    for (const item of rows) {
      const explicit = item.extraction === 'rule';
      const card = el('article', undefined, 'panel candidate-card');
      const label = item.status === 'conflict' ? '与已有记忆冲突' : item.current_version ? '已有版本，待复核' : explicit ? '新事实，待确认' : '待判断推断';
      card.setAttribute('aria-label', `${item.slot} · ${label}`);
      card.append(el('h3', item.slot + ' · ' + label), el('p', '用途 ' + item.purpose));
      const comparison = el('div', undefined, 'candidate-comparison');
      if (item.current) {
        comparison.append(evidence('当前生效 R' + item.current_version, item.current.value, item.current.source,
          item.current.effective, '生效时间'));
      }
      comparison.append(evidence(explicit ? '用户明确陈述 · 待确认' : '模型推断 · 待判断', item.value,
        {...item.provenance, evidence:item.evidence}, item.occurred, '来源时间'));
      card.append(comparison);
      const actions = el('div', undefined, 'actions');
      async function decide(accept) {
        await api('review', reviewInput(item, accept));
        selections.delete(item.id);
        card.remove();
      }
      const checkbox = el('input');
      checkbox.type = 'checkbox';
      checkbox.addEventListener('change', () => {
        if (checkbox.checked) selections.set(item.id, item);
        else selections.delete(item.id);
      });
      const choice = el('label','选中此候选','choice');
      choice.prepend(checkbox);
      const message = el('p');
      entries.set(item.id, {card, message});
      actions.append(button('接受', () => decide(true)), button('拒绝', () => decide(false), true));
      card.append(choice,actions,message);
      (explicit ? reported : inferred).append(card);
    }
    for (const [title, cards] of [['用户明确陈述', reported], ['待判断推断', inferred]]) {
      if (!cards.childElementCount) continue;
      const group = el('section');
      group.setAttribute('aria-label', title);
      group.append(el('h2', title), cards);
      target.append(group);
    }
  }],
  conflicts: ['来源冲突', async target => {
    const cards = el('div', undefined, 'grid');
    target.append(cards);
    async function load(after) {
      const page = await api('source-conflicts?after=' + encodeURIComponent(after));
      if (!target.isConnected) return;
      cards.replaceChildren();
      if (!page.items.length) cards.append(el('p', '当前页没有待处理的来源冲突。', 'hint'));
      for (const item of page.items) {
        const card = panel(item.external_id);
        const original = el('div');
        const openSource = button('查看保留的原文', async () => {
          original.replaceChildren();
          const source = await api('source/locate', {app:item.app, session:item.session, external_id:item.external_id});
          if (!card.isConnected) return;
          renderSourceLocation(original, source, '保留的原文段落').focus();
        }, true);
        card.append(el('p', '冲突回执 #' + item.id), el('small', item.app + ' / ' + item.purpose + ' / ' + item.session),
          el('p', new Date(item.recorded).toLocaleString()), openSource, original,
          button('确认保留原记录', async () => {
            await api('source-conflicts/dismiss', { id:item.id });
            await load(after);
          }));
        cards.append(card);
      }
      if (after !== '0') cards.append(button('返回第一页', () => load('0'), true));
      if (page.next_after) cards.append(button('下一页', () => load(page.next_after)));
    }
    await load('0');
  }],
  consent: ['用途授权', async target => {
    const data = await api('export');
    if (!target.isConnected) return;
    const grid = el('div', undefined, 'grid');
    grid.append(receipt('新增用途授权', [
      ['app','应用标识'],['purpose','用途','text','support'],
      ['expires','有效至（本地时间）','datetime-local',date(Date.now()+86400000)],['read','读','checkbox',true],
      ['write','写','checkbox',true],['auto','自动采信明确陈述','checkbox'],['model','允许发送文本至服务配置的模型','checkbox']
    ], async values => {
      await api('consent',{ app:values.app, purpose:values.purpose, expires:iso(values.expires), read:!!values.read,
        write:!!values.write, auto_accept:!!values.auto, allow_model:!!values.model });
      await switchTo('consent');
      return { applied:true };
    }));
    const active = panel('有效授权');
    const deadlineFormat = new Intl.DateTimeFormat('zh-CN', {
      year:'numeric', month:'2-digit', day:'2-digit', hour:'2-digit', minute:'2-digit', second:'2-digit',
      timeZoneName:'short'
    });
    for (const grant of data.consents) {
      const card = el('article', undefined, 'consent-card');
      const fields = el('dl');
      const scope = [
        grant.read && '读', grant.write && '写', grant.auto_accept && '自动采信明确陈述',
        grant.allow_model && '允许发送文本至服务配置的模型'
      ].filter(Boolean).join('、');
      const expiry = el('time', deadlineFormat.format(new Date(grant.expires)));
      expiry.dateTime = grant.expires;
      for (const [label, value] of [['主体',data.subject],['用途',grant.purpose],['范围',scope],['有效至',expiry]]) {
        const field = el('dd');
        field.append(value);
        fields.append(el('dt', label), field);
      }
      const revoke = button('撤销', async () => {
        await api('consent/revoke', { app:grant.app, purpose:grant.purpose, key:key() });
        await switchTo('consent');
      }, true);
      revoke.setAttribute('aria-label', '撤销 ' + grant.app + ' 的 ' + grant.purpose + ' 授权');
      card.append(el('h3', grant.app), fields, revoke);
      active.append(card);
    }
    if (!data.consents.length) active.append(el('p','暂无有效授权。','hint'));
    grid.append(active);
    target.append(grid);
  }],
  recall: ['召回与解释', target => target.append(personalRecall())],
  source: ['应用写入', target => {
    const grid = el('div', undefined, 'grid');
    const source = receipt('登记来源', [['subject','用户标识'],['purpose','用途','text','support'],
      ['session','会话标识'],['external_id','段落编号'],['time','事件时间（本地时间）','datetime-local',date(Date.now()-60000)],
      ['kind','来源分类（user / quotation / transient）','text','user'],['statement','来源文本','area']],
    values => api('source',{ subject:values.subject, purpose:values.purpose, session:values.session, external_id:values.external_id,
      occurred:iso(values.time), kind:values.kind, statement:values.statement.trim() }));
    const status = receipt('查询提取进度', [['id','任务编号']],
      values => api('extract/jobs?id=' + encodeURIComponent(values.id)));
    const extract = receipt('提交提取任务', [['subject','用户标识'],['purpose','用途','text','support'],['source','来源摘要']],
      async values => {
        const result = await api('extract/jobs', values);
        if (result.job_id) status.querySelector('input[name="id"]').value = result.job_id;
        return result;
      });
    grid.append(source,extract,status);
    target.append(grid);
  }],
  forget: ['遗忘与撤回', target => {
    const status = receipt('查询遗忘进度', [['id','操作编号']],
      values => api('forget?id=' + encodeURIComponent(values.id)));
    target.append(personalForget(status.querySelector('input[name="id"]')), status, receipt('撤回分享链接', [['url','分享链接']], values => {
      const url = new URL(values.url);
      if (url.origin !== location.origin || url.pathname !== '/share') throw new Error('请使用本站分享链接');
      return api('share/revoke',{ token:url.hash.slice(1), key:key() });
    }));
  }],
  extraction: ['提取进度', target => {
    target.append(receipt('按编号查询提取进度', [['id','任务编号']],
      values => api('extract/jobs?id=' + encodeURIComponent(values.id))));
  }],
  audit: ['操作审计', target => {
    target.append(receipt('读取摘要', [['after','起始游标','number','0']], values => api('audit?after=' + encodeURIComponent(values.after))));
    if (session.who.role !== 'admin') return;
    target.append(receipt('保留策略', [['raw','原文保留天数','number','14'],['facts','事实保留天数','number','180']],
      values => api('policy',{ source_days:Number(values.raw), fact_days:Number(values.facts) },'PUT')));
    const sweep = panel('过期回收');
    const details = el('pre');
    details.hidden = true;
    sweep.append(button('清理已过期内容', async () => {
      showJSON(details, await api('sweep',{}));
      details.hidden = false;
    }), details);
    target.append(sweep);
  }]
};

async function switchTo(section) {
  session.section = section;
  const generation = ++session.generation;
  const target = el('div');
  get('#content').replaceChildren(target);
  get('#title').textContent = sections[section][0];
  for (const item of get('#nav').children) item.setAttribute('aria-current', String(item.dataset.section === section));
  try { await sections[section][1](target); }
  catch (error) {
    if (generation === session.generation) target.replaceChildren(el('p',error.message,'panel'));
  }
}

async function startShare() {
  const token = location.hash.slice(1);
  history.replaceState(null,'','/share');
  const target = get('#shared');
  try {
    const fact = await api('shared',{ token });
    target.replaceChildren(el('h1',fact.slot),el('p',fact.value),el('small','版本 ' + fact.version));
  } catch (error) { target.replaceChildren(el('h1','共享资料'),el('p',error.message)); }
}

if (get('#shared')) {
  startShare();
} else {
  get('#login form').addEventListener('submit', event => {
    event.preventDefault();
    perform(event.submitter, async () => {
      const token = new FormData(event.currentTarget).get('token');
      session.token = token.trim();
      try { session.who = await api('session'); }
      catch (error) { session.token = ''; throw error; }
      const allowed = { owner:['facts','pending','conflicts','consent','recall','team','forget','extraction','audit'], app:['source','recall'],
        admin:['audit','team'], audit:['audit'] }[session.who.role];
      for (const section of allowed) {
        const item = button(sections[section][0], () => switchTo(section), true);
        item.dataset.section = section;
        get('#nav').append(item);
      }
      get('#session-name').textContent = session.who.tenant + ' / ' + session.who.actor;
      get('#login input').value = '';
      get('#login').hidden = true;
      get('#workspace').hidden = false;
      get('#refresh').hidden = false;
      await switchTo(allowed[0]);
    });
  });
  get('#refresh').addEventListener('click', () => switchTo(session.section));
  get('#disconnect').addEventListener('click', () => location.replace('/'));
}
