'use strict';

{
  const picker = value => encodeURIComponent(value);
  const path = space => 'team-spaces/' + picker(space.space_id);
  const purpose = space => '?purpose=' + picker(space.purpose);
  const keyHeader = value => ({ 'Idempotency-Key': value });
  const checkbox = (name, label, selected = false) => [name, label, 'checkbox', selected];
  const states = { awaiting_review: '待双人审核', published: '已发布', rejected: '已退回', disputed: '待处理冲突',
    withdrawn: '已撤回', superseded: '已替代' };
  const decisions = { approve: '同意发布', reject: '退回', dispute: '标记矛盾' };
  const queueReasons = { 'source-withdrawn': '来源已撤回', 'evidence-expired': '证据已过期', 'evidence-expires-soon': '证据即将到期' };
  const teamRoles = { reader: '读者', author: '作者', reviewer: '评审人', maintainer: '维护者' };
  const localTime = value => new Date(value).toLocaleString();

  function showReceipt(node, data) {
    showJSON(node, data);
    node.hidden = false;
  }

  function claimCard(claim, space, review = false) {
    const node = panel(claim.topic + ' · ' + (states[claim.review_state] ?? claim.review_state));
    node.classList.add('knowledge-card');
    node.append(el('p', '版本 ' + claim.claim_rev + ' · ' + claim.claim_id, 'hint'));
    if (claim.applicability) node.append(el('p', '适用范围 · ' + claim.applicability));
    if (!claim.sentences?.length) {
      if (queueReasons[claim.review_reason]) node.append(el('p', queueReasons[claim.review_reason]));
      node.append(el('p', claim.review_state === 'superseded' ? '此结论已有后续版本。' : '当前条件下无法访问原结论与证据。'));
      return node;
    }
    node.append(el('p', '用途 · ' + claim.purpose), el('p', '有效期 · ' + localTime(claim.valid_from) + ' 至 ' + localTime(claim.expires_at), 'hint'));
    if (claim.explanation) node.append(el('p', claim.explanation, 'hint'));
    if (claim.evidence_status) node.append(el('p', claim.evidence_status === 'review-required' ?
      '引用原文有变更 · 待复核' : '来源暂未同步 · 显示上次获准的版本', 'hint'));
    for (const [index, sentence] of (claim.sentences ?? []).entries()) {
      const row = el('section', undefined, 'knowledge-sentence');
      const statement = el('div');
      statement.append(el('h3', sentence));
      const evidence = el('div');
      for (const cite of (claim.citations ?? []).filter(item => item.sentence === index)) {
        const excerpt = el('section', undefined, 'knowledge-evidence');
        const source = el('h4', '获准原文 · 授权 v' + cite.grant_rev);
        source.tabIndex = -1;
        const back = button('返回当前段落', () => link.focus(), true);
        function show(fragment, paragraph) {
          excerpt.replaceChildren(source);
          if (fragment) excerpt.append(el('blockquote', paragraph?.text ?? fragment.excerpt),
            el('small', fragment.document ? documentPosition(fragment.document) :
              '来源 ' + fragment.source + ' · 字节 ' + fragment.start + '–' + fragment.end),
            el('small', '用途 ' + claim.purpose + ' · 授权至 ' + localTime(fragment.expires_at)));
          else excerpt.append(el('p', '此处证据目前不可访问。'));
          excerpt.append(back);
        }
        const link = button(cite.document ? '定位原文 · ' + cite.document.path : '查看原文 · 授权 v' + cite.grant_rev, async () => {
          excerpt.replaceChildren(source, el('p', '正在核对当前授权…'));
          excerpt.hidden = false;
          try {
            const current = await api(path(space) + '/claims/' + picker(claim.claim_id) + purpose(space));
            if (!node.isConnected) return;
            if (!current.sentences?.length) {
              const replacement = claimCard(current, space, review);
              node.replaceWith(replacement);
              focusHeading(replacement);
              return;
            }
            const fragment = (current.citations ?? []).find(item => item.sentence === index && item.nomination_id === cite.nomination_id &&
              item.start === cite.start && item.end === cite.end && item.grant_rev === cite.grant_rev);
            const original = fragment?.document ? await api(fragment.document.url.slice('/api/'.length)) : null;
            if (!node.isConnected) return;
            show(fragment, original?.paragraphs[0]);
            source.focus();
          } catch (error) {
            if (!node.isConnected) return;
            node.replaceChildren(el('h2', '此结论当前不可访问'));
            focusHeading(node);
            if (error.status !== 404 && error.status !== 403) throw error;
          }
        }, true);
        statement.append(link);
        if (review) show(cite);
        excerpt.hidden = !review;
        evidence.append(excerpt);
      }
      row.append(statement, evidence);
      node.append(row);
    }
    if (claim.supersedes) {
      const lineage = el('section');
      const list = el('ul', undefined, 'knowledge-lineage');
      const current = el('li', `当前版本 v${claim.claim_rev} · ${claim.claim_id}`);
      const prior = el('li', '来源版本 · ' + claim.supersedes);
      const ancestors = el('ul');
      ancestors.append(prior);
      current.append(ancestors);
      list.append(current);
      lineage.append(el('h3', '知识版本关系'), list);
      node.append(lineage);
    }
    if (claim.review_reason) node.append(el('p', '审核状态 · ' + claim.review_reason));
    if (review) {
      const votes = el('section', undefined, 'knowledge-votes');
      votes.append(el('h3', '独立评审记录'));
      for (const vote of claim.review_votes ?? []) {
        const result = el('div');
        result.append(el('p', vote.actor + ' · ' + (decisions[vote.decision] ?? vote.decision)), el('p', vote.reason));
        if (vote.decided_at) {
          const when = el('time', localTime(vote.decided_at));
          when.dateTime = vote.decided_at;
          result.append(when);
        }
        votes.append(result);
      }
      if (claim.review_state === 'awaiting_review') votes.append(el('p', '已记录 ' + claim.review_votes.length + ' / 2 份独立决定。'));
      node.append(votes);
    }
    return node;
  }

  function focusHeading(node) {
    const heading = node.querySelector('h2');
    heading.tabIndex = -1;
    heading.focus();
  }

  async function teamHome(target, choose) {
    const list = await api('team-spaces');
    if (!target.isConnected) return;
    const team = panel('团队空间');
    const detail = el('div', undefined, 'knowledge-workspace');
    for (const item of list) {
      team.append(button([item.label, item.purpose ?? '', item.role ?? ''].filter(Boolean).join(' · '),
        () => teamSpace(detail, item), true));
    }
    if (!list.length) team.append(el('p', '当前没有已授权的团队空间。'));
    const newSpace = receipt('创建空间或更新项目用途', [
      ['id', '空间标识'], ['label', '工作区名称'], ['purpose', '项目用途'],
      ['policy_rev', '当前策略修订，首次创建填 0', 'number', '0'], checkbox('active', '启用此用途', true)
    ], async fields => {
      const result = await api('team-spaces/' + picker(fields.id), { label: fields.label, purpose: fields.purpose,
        policy_rev: Number(fields.policy_rev), active: !!fields.active }, 'PUT');
      await teamHome(target, result);
      return result;
    });
    target.replaceChildren(team, newSpace, detail);
    if (choose) await teamSpace(detail, choose);
  }

  async function teamSpace(target, space) {
    const base = path(space);
    const node = el('div');
    target.replaceChildren(node);
    const heading = panel(space.label);
    heading.append(el('p', [space.space_id, space.purpose, '策略 v' + space.policy_rev, space.role,
      space.can_export ? '可导出当前用途' : '只在线查看'].filter(Boolean).join(' · ')));
    node.append(heading);
    if (!space.purpose) return;
    const search = panel('团队知识搜索');
    const answers = el('div');
    answers.setAttribute('aria-live', 'polite');
    let searchRequest = 0;
    const runSearch = async (values, exporting) => {
      const request = exporting ? null : ++searchRequest;
      const body = { purpose: space.purpose, query: values.query.trim(), mode: values.hybrid ? 'hybrid' : 'keywords' };
      if (values.as_of) body.as_of = iso(values.as_of);
      if (!exporting) answers.replaceChildren();
      const data = await api(base + (exporting ? '/export' : '/search'), body);
      if (!node.isConnected || (!exporting && request !== searchRequest)) return;
      if (exporting) {
        const url = URL.createObjectURL(new Blob([JSON.stringify(data, null, 2)], { type: 'application/json' }));
        const download = el('a');
        download.href = url;
        download.download = space.space_id + '-knowledge.json';
        download.click();
        setTimeout(() => URL.revokeObjectURL(url), 0);
        return;
      }
      const note = data.refusal ? '没有可用的已审核知识。' :
        '召回 ' + data.hits.length + ' 条 · ' + (data.mode === 'hybrid' ? '关键词与语义' : '关键词');
      answers.replaceChildren(el('p', note), el('p', `检索用途 · ${space.purpose} · 策略 v${data.policy_rev} · 撤回水位 ${data.withdrawal_seq} · 索引水位 ${data.indexed_seq}`, 'hint'),
        ...data.hits.map(claim => claimCard(claim, space)));
    };
    search.append(form([['query', '查询问题'], ['as_of', '历史时点', 'datetime-local', '', true],
      checkbox('hybrid', '同时使用语义搜索')], '搜索团队知识', values => runSearch(values, false)));
    if (space.can_export) search.append(button('按当前权限下载搜索结果', () =>
      runSearch(Object.fromEntries(new FormData(search.querySelector('form'))), true), true));
    search.append(answers);
    node.append(search);

    if (space.role === 'maintainer') {
      node.append(teamMembershipPanel(space, revision => {
        space.policy_rev = revision;
        heading.querySelector('p').textContent = [space.space_id, space.purpose, '策略 v' + revision, space.role,
          space.can_export ? '可导出当前用途' : '只在线查看'].join(' · ');
      }));
    }
    if (session.who.role === 'owner' && ['author', 'maintainer'].includes(space.role)) showNomination(node, space);
    let draft;
    if (['author', 'maintainer'].includes(space.role)) {
      draft = receipt('提交带引证的知识草案', [
        ['key', '请求键', 'text', key()], ['topic', '主题标识'], ['applicability', '适用条件'],
        ['valid_from', '生效时间', 'datetime-local', date(Date.now() - 60000)], ['supersedes', '上一版本编号', 'text', '', true],
        ['nominations', '提名编号和授权版本（JSON）', 'area', '[{"id":"","revision":1}]'],
        ['sentences', '草案句子（JSON）', 'area', '[]'], ['spans', '逐句引证范围（JSON）', 'area', '[]'],
        checkbox('use_model', '允许模型在已授权证据内拟稿')
      ], values => {
        const citations = JSON.parse(values.nominations);
        const body = { purpose: space.purpose, topic: values.topic, applicability: values.applicability,
          valid_from: iso(values.valid_from), nomination_ids: citations.map(cite => cite.id), grant_revisions: citations.map(cite => cite.revision),
          sentences: JSON.parse(values.sentences), evidence_spans: JSON.parse(values.spans), use_model: !!values.use_model };
        if (values.supersedes) body.supersedes = values.supersedes;
        return api(base + '/claims', body, 'POST', keyHeader(values.key));
      });
      node.append(draft);
    }
    const clearReview = showReview(node, space, draft);
    if (['author', 'reviewer', 'maintainer'].includes(space.role)) node.append(documentWorkspace(space, () => {
      searchRequest++;
      answers.replaceChildren();
      clearReview();
    }));
    if (session.who.role === 'owner') showWithdrawal(node, () => {
      searchRequest++;
      answers.replaceChildren();
      clearReview();
    });
    if (space.role === 'maintainer') showMaintenance(node, space);
  }

  function documentPosition(reference) {
    return reference.path + ' · ' + reference.revision + ' · 第 ' +
      reference.start_line + '–' + reference.end_line + ' 行';
  }

  function documentWorkspace(space, clearSearch) {
    const reviewer = ['maintainer', 'reviewer'].includes(space.role);
    const maintainer = space.role === 'maintainer';
    const author = ['author', 'maintainer'].includes(space.role);
    const base = path(space);
    const byPurpose = purpose(space);
    const node = panel('Git 文档与变更复核');
    const catalog = el('div');
    const preview = el('section');
    const sources = el('div');
    const sourceInfo = el('section');
    const queue = el('div');
    const investigation = el('section');
    let previewRequest = 0, sourceRequest = 0, impactRequest = 0;

    async function openDocument(id) {
      const request = ++previewRequest;
      const item = await api(base + '/documents/' + picker(id) + byPurpose);
      if (!node.isConnected || request !== previewRequest) return;
      preview.replaceChildren(el('h3', item.path), el('p', item.revision, 'hint'));
      for (const paragraph of item.paragraphs) {
        const fragment = el('section', undefined, 'knowledge-evidence');
        if (paragraph.heading) fragment.append(el('h4', paragraph.heading));
        fragment.append(el('blockquote', paragraph.text), el('small', documentPosition({ ...item, ...paragraph })));
        if (author) fragment.append(button('提名此段落', async () => {
          const saved = await api(base + '/documents/' + picker(id) + '/nominate', {
            purpose: space.purpose, revision: item.revision, anchor: paragraph.anchor, expires_at: iso(Date.now() + 7 * 86400000),
          });
          fragment.append(el('p', '已提名 · ' + saved.nomination_id + ' · 授权 v' + saved.grant_rev + ' · 字节 ' + saved.start + '–' + saved.end));
        }, true));
        preview.append(fragment);
      }
    }
    async function refreshCatalog() {
      const records = await api(base + '/documents' + byPurpose);
      catalog.replaceChildren(...records.map(item => button(item.path, () => openDocument(item.document_id), true)));
      if (!records.length) catalog.append(el('p', '当前没有已同步的文档。'));
    }
    node.append(button('浏览已同步文档', refreshCatalog, true), catalog, preview);
    async function openSource(id) {
      const request = ++sourceRequest;
      const resource = base + '/document-sources/' + picker(id);
      const source = await api(resource + byPurpose);
      if (!node.isConnected || request !== sourceRequest) return;
      const status = { unseen: '待首次同步', synced: '已同步', unchanged: '没有新修订', offline: '暂时离线',
        'invalid-batch': '批次校验失败', 'access-revoked': '读取权限已撤回' };
      sourceInfo.replaceChildren(el('h3', source.source_id), el('p', [source.repository, source.branch, status[source.status]].join(' · ')),
        el('p', '允许路径 · ' + source.prefixes.join('、')), el('p', '最后成功提交 · ' + (source.last_success_sha ?? '尚无')),
        el('p', source.last_success_at ? '同步于 ' + localTime(source.last_success_at) : '尚无成功同步记录', 'hint'));
      if (maintainer && source.enabled) {
        sourceInfo.append(button('同步此来源', async () => {
          await api(resource + '/sync' + byPurpose, undefined, 'POST');
          preview.replaceChildren();
          clearSearch();
          await Promise.all([openSource(id), refreshCatalog(), refreshImpacts()]);
        }, true));
        const permissions = el('details');
        permissions.append(el('summary', '读取授权'), button('撤回来源读取权', async () => {
          await api(resource + byPurpose, {enabled: false}, 'PUT');
          preview.replaceChildren();
          clearSearch();
          await Promise.all([openSource(id), refreshCatalog(), refreshImpacts()]);
        }, true));
        sourceInfo.append(permissions);
      }
      const log = el('ul');
      const kinds = { added: '新增', modified: '修改', renamed: '改名', deleted: '删除', 'access-revoked': '撤权' };
      for (const run of source.runs ?? []) {
        const line = el('li', [status[run.status], localTime(run.created_at), run.revision_sha, run.actor].filter(Boolean).join(' · '));
        if (run.changes.length) {
          const changes = el('ul');
          for (const change of run.changes) changes.append(el('li',
            [kinds[change.kind], change.previous_path, change.path].filter(Boolean).join(' · ')));
          line.append(changes);
        }
        log.append(line);
      }
      const history = el('details');
      history.append(el('summary', '同步记录'), log);
      sourceInfo.append(history);
    }
    async function refreshSources() {
      const records = await api(base + '/document-sources' + byPurpose);
      sources.replaceChildren(...records.map(item => button(item.source_id, () => openSource(item.source_id), true)));
      if (!records.length) sources.append(el('p', '暂无已登记的来源。'));
    }
    function versionEvidence(title, version) {
      const item = el('section', undefined, 'knowledge-evidence');
      item.append(el('h4', title));
      for (const paragraph of version?.paragraphs ?? []) item.append(el('small',
        documentPosition({ ...version, ...paragraph })), el('blockquote', paragraph.text));
      if (!version?.paragraphs?.length) item.append(el('p', '此版本没有对应段落。'));
      return item;
    }
    async function openImpact(id) {
      const request = ++impactRequest;
      const resource = base + '/document-impacts/' + picker(id) + byPurpose;
      const item = await api(resource);
      if (!node.isConnected || request !== impactRequest) return;
      const compare = el('div', undefined, 'document-compare');
      compare.append(versionEvidence('已引用的段落', item.old_document), versionEvidence('新版本段落', item.new_document));
      for (const evidence of item.other_evidence ?? []) compare.append(versionEvidence('同主题的其他来源', evidence));
      investigation.replaceChildren(el('h3', item.topic + ' · 来源复核'),
        el('p', (item.old_claim ?? []).join(' ')), compare);
      if (item.old_approvals?.length) {
        const votes = el('ul');
        for (const vote of item.old_approvals) votes.append(el('li', vote.actor + ' · ' + vote.reason));
        investigation.append(el('h4', '原结论的审批依据'), votes);
      }
      if (item.decision) {
        investigation.append(el('p', [item.decision.action, item.decision.actor, item.decision.reason, localTime(item.decision.decided_at)].join(' · ')));
      } else {
        investigation.append(form([['action', '决定（keep / replace / merge / withdraw）'],
          ['successor', '已批准的后续结论编号', 'text', '', true], ['reason', '决议理由']], '记录复核决定', async values => {
          await api(resource, {action: values.action, successor_claim_id: values.successor, reason: values.reason});
          clearSearch();
          await Promise.all([openImpact(id), refreshImpacts()]);
        }));
      }
    }
    async function refreshImpacts() {
      const records = await api(base + '/document-impacts' + byPurpose);
      const tags = { modified: '原文改版', deleted: '文档删除', 'access-revoked': '来源撤权' };
      queue.replaceChildren(...records.map(item => button(
        [item.decision ? '已决议' : '待复核', tags[item.kind], item.claim_id].join(' · '), () => openImpact(item.impact_id), true)));
      if (!records.length) queue.append(el('p', '没有需要查看的来源变更。'));
    }
    if (reviewer) node.append(button('读取文档来源', refreshSources, true), sources, sourceInfo,
      button('查看来源变更队列', refreshImpacts, true), queue, investigation);
    if (maintainer) {
      const settings = el('details');
      settings.append(el('summary', '连接只读 Git 来源'), form([
        ['id', '来源标识'], ['repository', '已授权的仓库别名'], ['branch', '分支', 'text', 'main'],
        ['prefixes', '允许目录（每行一个）', 'area', 'docs'], ['interval', '同步间隔（分钟）', 'number', '30'],
        ['audience', '可读取角色（members 或 reviewers）', 'text', 'members'],
      ], '保存来源', async values => {
        const id = picker(values.id);
        await api(base + '/document-sources/' + id + byPurpose, {enabled: true, repository: values.repository,
          branch: values.branch, prefixes: values.prefixes.split(/\r?\n/).map(word => word.trim()).filter(Boolean),
          interval_minutes: Number(values.interval), audience: values.audience}, 'PUT');
        await Promise.all([refreshSources(), openSource(values.id)]);
      }));
      node.append(settings);
    }
    return node;
  }

  function teamMembershipPanel(space, updateRevision) {
    const node = panel('成员与导出权限');
    const resource = path(space) + '/membership';
    const rows = el('div');
    const details = el('div');
    const result = el('section', undefined, 'membership-preview');
    let members = [], next = '', readVersion = 0, editVersion = 0, staged, editingMember;
    const exportScope = member => member.can_export && member.active && (!member.expires_at || Date.parse(member.expires_at) > Date.now())
      ? '当前用途内获准读取的已发布知识及其可引用片段' : '没有可导出的内容';
    const deadline = member => {
      if (!member.expires_at) return el('span', '无预设截止时间');
      const time = el('time', localTime(member.expires_at));
      time.dateTime = member.expires_at;
      return time;
    };
    const facts = member => {
      const list = el('dl', undefined, 'membership-facts');
      for (const [label, value] of [['成员', member.actor], ['职责', teamRoles[member.role]],
        ['有效期', deadline(member)], ['导出范围', exportScope(member)]]) {
        const description = el('dd');
        description.append(value);
        list.append(el('dt', label), description);
      }
      return list;
    };

    function edit(member) {
      invalidate();
      editingMember = member;
      controls.elements.actor.value = member.actor;
      controls.elements.role.value = member.role;
      controls.elements.expires_at.value = member.expires_at ? date(Date.parse(member.expires_at)) : '';
      controls.elements.can_export.checked = member.can_export;
      controls.elements.active.checked = member.active;
      controls.elements.actor.focus();
    }

    async function load(after = '') {
      const request = ++readVersion;
      const response = await api(resource + purpose(space) + (after ? '&after=' + picker(after) : ''));
      if (request !== readVersion || !node.isConnected) return;
      if (after && response.policy_rev !== space.policy_rev) return load();
      if (response.policy_rev !== space.policy_rev) invalidate();
      updateRevision(response.policy_rev);
      members = after ? members.concat(response.members) : response.members;
      next = response.next_actor;
      more.hidden = !next;
      details.textContent = `${space.label} · ${response.space_id} · 用途 ${response.purpose} · 策略 v${response.policy_rev}`;
      rows.replaceChildren();
      for (const [group, selects] of [
        ['设有截止时间', member => member.status === 'active' && member.expires_at],
        ['持续有效', member => member.status === 'active' && !member.expires_at],
        ['已过期', member => member.status === 'expired'], ['已停用', member => member.status === 'disabled'],
      ]) {
        const items = members.filter(selects);
        if (!items.length) continue;
        const section = el('section', undefined, 'membership-group');
        section.append(el('h3', group));
        for (const member of items) {
          const item = el('article');
          item.append(facts(member));
          if (member.actor !== space.owner && (space.owner === session.who.actor || member.role !== 'maintainer')) {
            item.append(button('编辑 ' + member.actor, () => edit(member), true));
          }
          section.append(item);
        }
        rows.append(section);
      }
    }

    function invalidate() {
      editVersion++;
      staged = undefined;
      confirm.hidden = true;
      result.replaceChildren();
    }
    function show(title, member) {
      const heading = el('h3', title);
      heading.tabIndex = -1;
      result.replaceChildren(heading, el('p', `${space.label} · ${member.space_id} · 用途 ${member.purpose} · 策略 v${member.policy_rev}`), facts(member));
      heading.focus();
    }
    const controls = form([['actor', '成员标识'], ['role', '职责'], ['expires_at', '授权截止时间', 'datetime-local', '', true],
      checkbox('can_export', '允许导出当前用途'), checkbox('active', '成员访问有效', true)], '预览导出范围', async values => {
      invalidate();
      const version = editVersion;
      const body = { actor: values.actor, purpose: space.purpose, role: values.role,
        can_export: !!values.can_export, active: !!values.active, policy_rev: space.policy_rev };
      if (values.expires_at) body.expires_at = editingMember?.actor === values.actor && editingMember.expires_at &&
        values.expires_at === date(Date.parse(editingMember.expires_at)) ? editingMember.expires_at : iso(values.expires_at);
      else body.clear_expiry = true;
      const preview = await api(resource + '/preview', body);
      if (version !== editVersion || !node.isConnected) return;
      staged = body;
      confirm.hidden = false;
      show('拟授予的权限', preview);
    });
    const roles = el('select');
    roles.name = 'role';
    for (const [role, label] of Object.entries(teamRoles)) {
      if (role === 'maintainer' && space.owner !== session.who.actor) continue;
      const option = el('option', label);
      option.value = role;
      roles.append(option);
    }
    controls.elements.role.replaceWith(roles);
    controls.addEventListener('input', invalidate);
    const confirm = button('保存已预览的授权', async () => {
      if (!staged) return;
      const version = editVersion;
      const saved = await api(resource, staged, 'PUT');
      if (!node.isConnected) return;
      updateRevision(saved.policy_rev);
      if (version === editVersion) {
        invalidate();
        show('权限已保存', saved);
      }
      await load();
    });
    confirm.hidden = true;
    const more = button('更多授权', () => load(next), true);
    more.hidden = true;
    node.append(details, button('读取成员授权', () => load(), true), rows, more, controls, result, confirm);
    return node;
  }

  function showNomination(target, space) {
    const proposal = panel('来源提名预览');
    const output = el('div');
    output.setAttribute('aria-live', 'polite');
    let staged;
    let version = 0;
    function showNominationReceipt(data) {
      const heading = el('h3', data.nomination_id ? '提名已提交 · ' + data.nomination_id : '即将共享的片段');
      const boundary = el('p', `${space.label} · 用途 ${data.purpose} · 授权 v${data.grant_rev} · 截止 `);
      const deadline = el('time', localTime(data.expires_at));
      deadline.dateTime = data.expires_at;
      boundary.append(deadline);
      output.replaceChildren(heading, el('blockquote', data.excerpt), boundary,
        el('p', data.allow_model ? '允许本地模型使用这段文字。' : '本地模型不可使用这段文字。'),
        el('p', sourcePositionText(data.source_position)),
        el('p', `原文 ${data.source} · 字节 ${data.start}–${data.end}`));
      heading.tabIndex = -1;
      heading.focus();
    }
    const action = form([['source', '个人来源摘要'], ['start', '起始字节', 'number', '0'],
      ['end', '结束字节'], ['grant_rev', '授权版本', 'number', '1'],
      ['expires_at', '共享截止时间', 'datetime-local', date(Date.now() + 86400000)],
      checkbox('allow_model', '此片段可供本地模型使用')], '预览共享的文字', async values => {
      invalidate();
      const request = version;
      const body = { purpose: space.purpose, source: values.source, start: Number(values.start), end: Number(values.end),
        grant_rev: Number(values.grant_rev), expires_at: iso(values.expires_at), allow_model: !!values.allow_model };
      const data = await api(path(space) + '/nominations/preview', body);
      if (request !== version || !proposal.isConnected) return;
      staged = data.nomination_id ? null : body;
      confirm.hidden = !staged;
      showNominationReceipt(data);
    });
    function invalidate() {
      version++;
      staged = null;
      confirm.hidden = true;
      output.replaceChildren();
    }
    action.addEventListener('input', invalidate);
    function selectParagraph(id, statement) {
      invalidate();
      action.elements.source.value = id;
      action.elements.start.value = 0;
      action.elements.end.value = new TextEncoder().encode(statement).length;
      action.elements.start.focus();
    }
    const lookup = personalSourceLookup(source => selectParagraph(source.id, source.evidence));
    const personal = receipt('登记个人证据', [['statement', '本人经验原文', 'area']], async values => {
      const statement = values.statement.trim();
      const now = new Date().toISOString();
      const saved = await api('source', { subject: session.who.actor, purpose: 'personal', session: 'team-evidence',
        external_id: key(), occurred: now, kind: 'user', statement });
      if (proposal.isConnected) selectParagraph(saved.source, statement);
      return saved;
    });
    const confirm = button('确认提交已预览的提名', async () => {
      if (!staged) return;
      const request = version;
      const saved = await api(path(space) + '/nominations', staged);
      if (request !== version || !proposal.isConnected) return;
      staged = null;
      confirm.hidden = true;
      showNominationReceipt(saved);
    });
    confirm.hidden = true;
    proposal.append(action, output, confirm);
    target.append(personal, lookup, proposal);
  }

  function showReview(target, space, draft) {
    const area = panel('知识版本与评审');
    const details = el('div');
    const queue = el('div');
    const base = path(space);
    const suffix = purpose(space);
    const reviewer = ['reviewer', 'maintainer'].includes(space.role);
    let selected = 0;
    let queueLoaded = false;
    let queueRequest = 0;
    const queueEntries = new Map();
    const show = async (id, fromQueue = false) => {
      const request = ++selected;
      details.replaceChildren();
      const current = await api(base + '/claims/' + picker(id) + suffix);
      if (!area.isConnected || request !== selected) return;
      const card = claimCard(current, space, reviewer);
      details.replaceChildren(card);
      if (fromQueue) card.append(button('返回队列中的当前条目', () => queueEntries.get(id)?.focus(), true));
      if (reviewer && current.review_state === 'awaiting_review' && current.author !== session.who.actor &&
          !current.review_votes.some(vote => vote.actor === session.who.actor)) {
        const review = panel('提交独立审核');
        const ballot = form([['reason', '审核理由', 'area']], '提交审核决定', async fields => {
          await api(base + '/claims/' + picker(id) + '/votes' + suffix,
            { ...fields, claim_rev: current.claim_rev });
          await show(id);
        });
        const label = el('label', '审核决定');
        const decision = el('select');
        decision.name = 'decision';
        for (const [value, name] of Object.entries(decisions)) decision.append(new Option(name, value));
        label.append(decision);
        ballot.prepend(label);
        review.append(ballot);
        card.append(review);
      }
      if (draft && ['published', 'disputed', 'withdrawn'].includes(current.review_state)) {
        card.append(button('基于此版本拟稿', () => {
          const controls = draft.querySelector('form');
          controls.reset();
          controls.elements.key.value = key();
          controls.elements.valid_from.value = date(Date.now() - 60000);
          controls.elements.topic.value = current.topic;
          controls.elements.supersedes.value = current.claim_id;
          controls.elements.applicability.value = current.applicability ?? '';
          controls.elements.nominations.focus();
          draft.querySelector('pre').hidden = true;
        }, true));
      }
      if (space.role === 'maintainer') {
        const section = panel('分派复查');
        const status = el('p');
        status.setAttribute('role', 'status');
        section.append(form([['assignee', '审核人标识']], '保存复查负责人', async fields => {
          await api(base + '/claims/' + picker(id) + '/assignment' + suffix, fields);
          status.textContent = '已分派给 ' + fields.assignee;
          if (queueLoaded) await loadQueue();
        }), status);
        card.append(section);
      }
      focusHeading(card);
    };
    area.append(form([['id', '知识编号']], '读取结论与逐句出处', fields => show(fields.id)));
    async function loadQueue() {
      const request = ++queueRequest;
      queueLoaded = true;
      const values = await api(base + '/review-queue' + suffix);
      if (!area.isConnected || request !== queueRequest) return;
      queue.replaceChildren();
      queueEntries.clear();
      const groups = [
        ['来源已撤回', item => item.review_reason === 'source-withdrawn'],
        ['证据已过期', item => item.review_reason === 'evidence-expired'],
        ['结论有冲突', item => item.review_state === 'disputed'],
        ['来源即将到期', item => item.review_reason === 'evidence-expires-soon'],
        ['待处理评审', () => true],
      ];
      const remaining = new Set(values);
      for (const [title, match] of groups) {
        const items = [...remaining].filter(match);
        if (!items.length) continue;
        const group = panel(title);
        const list = el('ul', undefined, 'review-queue');
        for (const item of items) {
          remaining.delete(item);
          const row = el('li');
          const link = button(item.topic, () => show(item.claim_id, true), true);
          queueEntries.set(item.claim_id, link);
          row.append(link,
            el('small', ['证据截止 ' + localTime(item.expires_at), item.review_owner ? '复查负责人 ' + item.review_owner : '待分派'].join(' · ')));
          list.append(row);
        }
        group.append(list);
        queue.append(group);
      }
      if (!values.length) queue.append(el('p', '当前没有待处理项目。'));
    }
    if (reviewer) area.append(button('读取质量评审队列', loadQueue, true));
    area.append(queue, details);
    target.append(area);
    return () => {
      selected++;
      queueRequest++;
      queueLoaded = false;
      queueEntries.clear();
      details.replaceChildren();
      queue.replaceChildren();
    };
  }

  function showWithdrawal(target, clearEvidence) {
    const area = panel('撤回影响与处理进度');
    const output = el('div');
    output.setAttribute('aria-live', 'polite');
    let staged;
    let version = 0;
    const operation = form([['id', '提名编号'], ['key', '撤回请求键', 'text', key()]], '预览影响条数', async values => {
      const request = ++version;
      staged = null;
      output.replaceChildren();
      const result = await api('team-nominations/' + picker(values.id) + '/impact');
      if (request !== version || !area.isConnected) return;
      staged = values;
      const claims = el('ul');
      for (const id of result.claim_ids ?? []) claims.append(el('li', id));
      output.replaceChildren(el('p', `${result.space_id} · 影响 ${result.affected_count} 条知识`), claims);
      if (result.affected_count > claims.children.length) output.append(el('p', `显示前 ${claims.children.length} 条。`));
    });
    operation.addEventListener('input', () => { version++; staged = null; output.replaceChildren(); });
    function showStatus(data) {
      output.replaceChildren(el('p', `撤回水位 ${data.watermark} · ${data.index_caught_up ? '索引已追上' : '索引待更新'}`),
        el('p', '已影响 ' + data.affected_count + ' 条知识'));
      const items = el('ul');
      for (const claim of data.affected_claims) items.append(el('li',
        `${claim.space_id} · ${claim.claim_id} · 索引 ${claim.indexed_seq} · ${claim.needs_new_evidence ? '待补充证据' : '已撤回'}`));
      output.append(items);
    }
    const status = form([['id', '撤回操作编号']], '读取撤回回执', async values => {
      showStatus(await api('team-withdrawals/' + picker(values.id)));
    });
    area.append(operation, button('撤回已预览的提名', async () => {
      if (!staged) throw new Error('请先预览影响。');
      const result = await api('team-nominations/' + picker(staged.id) + '/withdraw', undefined, 'POST', keyHeader(staged.key));
      status.querySelector('input[name="id"]').value = result.id;
      clearEvidence();
      showStatus(result);
    }), output, status);
    target.append(area);
  }

  function showMaintenance(target, space) {
    const area = panel('检索质量与索引');
    const index = el('pre');
    index.hidden = true;
    const base = path(space);
    const suffix = purpose(space);
    const result = el('section', undefined, 'review-queue');
    result.setAttribute('aria-label', '评测回执');
    result.hidden = true;
    let selectedReport = 0;
    function check(summary, label) {
      return `${label} · ${summary?.checked ? `${summary.passed} / ${summary.checked} 通过` :
        summary ? '无标注样本' : '历史回执未记录'}`;
    }
    function showEvaluation(report, request) {
      if (!area.isConnected || request !== selectedReport) return;
      const freshness = report.freshness;
      result.replaceChildren(el('h3', '评测回执'), el('p', `评测编号 · ${report.evaluation_id}`, 'hint'));
      if (freshness) {
        const ratio = freshness.tracked_versions ? `${(100 * freshness.expired_versions / freshness.tracked_versions).toLocaleString(undefined, {maximumFractionDigits: 1})}%` : '暂无统计对象';
        result.append(el('p', `陈旧率 · ${ratio} · ${freshness.expired_versions} / ${freshness.tracked_versions} 个版本`),
          el('p', '统计范围为已发布或因证据到期撤回的版本 · ' + localTime(freshness.as_of), 'hint'));
      } else result.append(el('p', '陈旧率 · 历史回执未记录'));
      for (const [mode, summary] of Object.entries(report.summary ?? {})) {
        const group = panel(mode === 'keywords' ? '关键词检索' : '混合检索');
        group.append(el('p', check(summary.citation_check, '预期引用')),
          el('p', check(summary.isolation_check, '隔离样例')), el('p', `越权引用 · ${summary.leaks}`));
        const samples = el('ul');
        for (const row of (report.rows ?? []).filter(item => item.mode === mode)) {
          if (row.citation_correct !== undefined) samples.append(el('li', `${row.case_id} · ${row.citation_correct ? '命中预期引用' : '未命中预期引用'}`));
          if (row.isolation_passed !== undefined) samples.append(el('li', `${row.case_id} · ${row.isolation_passed ? '隔离通过' : '隔离失败'}`));
        }
        if (samples.children.length) {
          const checklist = el('details');
          checklist.append(el('summary', '逐题结果'), samples);
          group.append(checklist);
        }
        result.append(group);
      }
      const details = el('details');
      details.append(el('summary', '完整评测记录'), el('pre', JSON.stringify(report, null, 2)));
      result.append(details);
      result.hidden = false;
    }
    const status = form([['id', '评测编号']], '读取已保存的评测', async values => {
      const request = ++selectedReport;
      showEvaluation(await api(base + '/evaluations/' + picker(values.id) + suffix), request);
    });
    area.append(button('清除过时索引并补建一批', async () => showReceipt(index, await api(base + '/reindex' + suffix, {})), true), index,
      form([['cases', '问题集（JSON）', 'area']], '运行冻结问题集', async values => {
        const request = ++selectedReport;
        const report = await api(base + '/evaluations', { purpose: space.purpose, cases: JSON.parse(values.cases) });
        if (!area.isConnected || request !== selectedReport) return;
        status.querySelector('input[name="id"]').value = report.evaluation_id;
        showEvaluation(report, request);
      }), status, result);
    target.append(area);
  }

  sections.team = ['团队知识', teamHome];
}
