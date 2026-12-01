'use strict';
const $=id=>document.getElementById(id),node=(tag,t)=>{const n=document.createElement(tag);n.textContent=t;return n;};
let session={};
const tell=text=>{$('status').textContent=text;}, csv=text=>String(text||'').split(',').map(x=>x.trim()).filter(Boolean);
const guard=fn=>async e=>{e.preventDefault();const b=e.submitter||e.currentTarget;b.disabled=true;try{await fn(e);}catch(err){tell(err.message);}finally{b.disabled=false;}};
const button=(name,fn)=>{const n=node('button',name);n.type='button';n.onclick=guard(fn);return n;};
const grantLabel=g=>g.items.join(', ')+' · '+[g.search&&'检索',g.model&&'模型上下文',g.export&&'导出'].filter(Boolean).join('、')+' · 截止 '+g.until;
const form=(id,fn)=>{$(id).onsubmit=guard(e=>fn(Object.fromEntries(new FormData(e.target))));};
async function api(path,data,method){
  const url='/api/team-spaces/'+encodeURIComponent(session.space)+'/'+path+'?purpose='+encodeURIComponent(session.purpose);
  const headers={Authorization:'Bearer '+session.token};const options={headers,method:method||(data===undefined?'GET':'POST')};
  if(data!==undefined){headers['Content-Type']='application/json';options.body=JSON.stringify(data);}
  const r=await fetch(url,options),obj=await r.json();if(!r.ok)throw Error(obj.error||'请求失败');return obj;
}
async function refresh(){
  const data=await api('packages'),catalog=$('catalog');catalog.replaceChildren();
  if(!data.length)catalog.textContent='暂无可见知识包。';
  for(const p of data){
    const c=node('article',p.publisher+' / '+p.package+' · v'+p.version+' · '+(p.items||[]).join(', '));catalog.append(c);
    if(p.publisher===session.space)c.append(button('查看覆盖',async()=>{
      const r=await api('packages/'+p.package+'/coverage'),list=node('div','');
      const subs=r.subscribers||[];list.append(node('p','已接收当前版本 '+subs.filter(x=>x.current).length+'/'+subs.length));
      for(const x of subs){const row=node('p',x.consumer+' · 水位 '+x.watermark+' · '+(x.online?'在线':'离线')+' · 待处理 '+x.pending);
        row.append(node('small',' · '+grantLabel(x.grant)));
        if(!x.confirmed)row.append(button('确认订阅',async()=>{await api('subscriptions/'+x.subscription+'/confirm',{consumer:x.consumer});await refresh();tell('发布方已确认订阅。');}));list.append(row);}
      c.querySelector('div')?.remove();c.append(list);
    }));
  }
  const box=$('inbox');box.replaceChildren();
  let subscriptions;try{subscriptions=await api('subscriptions');}catch(err){box.textContent=err.message;return;}
  if(!subscriptions.length)box.textContent='本空间还没有订阅。';
  for(const s of subscriptions){
    const c=node('article','订阅 '+s.grant.publisher+'/'+s.grant.package+' · '+s.id+' · 水位 '+s.watermark+' · '+(s.confirmed_by?'已确认':'待发布方确认'));
    c.append(node('p',grantLabel(s.grant)));
    if(s.confirmed_by){c.append(button('同步授权与水位',async()=>{await api('subscriptions/'+s.id+'/sync',{online:true});await refresh();tell('水位已同步。');}));
      c.append(button('断开订阅连接',async()=>{await api('subscriptions/'+s.id+'/sync',{online:false});await refresh();}));}
    const notes=s.explanations||[];
    for(const v of notes){const n=node('p',v.item+' · '+v.region+' · '+v.status+' · v'+v.revision+' · '+v.question+' · '+v.basis);
      if(v.status==='pending')n.append(button('批准地区解释',async()=>{await api('subscriptions/'+s.id+'/review',{item:v.item,revision:v.revision});await refresh();tell('地区复核已保存。');}));c.append(n);}
    if(s.confirmed_by){const d=node('details','');d.append(node('summary','提交地区解释'));const f=node('form','');
      for(const [name,title] of [['item','条目名'],['basis','本地已批依据编号'],['region','地区'],['question','受影响的本地问题'],['until','截止 UTC']]){const l=node('label',title),i=node('input','');i.name=name;i.required=true;l.append(i);f.append(l);}
      f.append(node('button','提交复核'));f.onsubmit=guard(async()=>{const v=Object.fromEntries(new FormData(f));v.revision=Math.max(0,...notes.filter(n=>n.item===v.item).map(n=>n.revision));await api('subscriptions/'+s.id+'/explain',v);await refresh();tell('已提交地区解释。');});d.append(f);c.append(d);}
    box.append(c);
  }
}
form('session',async f=>{session=f;for(const id of ['catalog','inbox','preview','hits'])$(id).replaceChildren();await refresh();tell('空间已连接。');});
form('right',async f=>{const r=await api('regrant/'+encodeURIComponent(f.id),{expected:Number(f.expected),allowed:!!f.allowed},'PUT');tell('来源授权版本 '+r.revision);});
form('publish',async f=>{
  const items={};for(const line of f.items.split(/\r?\n/).filter(x=>x.trim())){const [k,v]=line.split('=');if(!k||!v)throw Error('每行需要一个条目名和知识编号。');items[k.trim()]=v.trim();}
  const plan={expected:Number(f.expected),audience:csv(f.audience),items},p=await api('packages/'+f.id+'/preview',plan);
  const n=$('preview');n.replaceChildren(node('p','新增 '+(p.added||[]).join(', ')+' · 修改 '+(p.changed||[]).join(', ')+' · 撤回 '+(p.removed||[]).join(', ')),node('p','来源不允许转授 '+Object.keys(p.blocked||{}).join(', ')));
  n.append(button('发布预览中的可转授条目',async()=>{plan.items=Object.fromEntries(Object.entries(items).filter(([k])=>p.items[k]));await api('packages/'+f.id+'/publish',plan);await refresh();n.replaceChildren();tell('已发布 v'+p.version);}));
});
form('request',async f=>{const r=await api('subscriptions',{publisher:f.publisher,package:f.package,items:csv(f.items),until:f.until,search:!!f.search,model:!!f.model,export:!!f.export});await refresh();tell('已申请 '+r.id);});
form('search',async f=>{const r=await api(f.operation,{purpose:session.purpose,query:f.query,region:f.region,limit:20}),n=$('hits');n.replaceChildren();
  if(!r.hits?.length)n.textContent='当前用途下没有可用依据。';
  for(const h of r.hits||[]){const o=h.package_origin,c=node('article','');c.append(node('strong',(h.sentences||[]).join(' ')),node('p',h.applicability+' · '+h.space_id+' · '+h.explanation+(o?' · '+o.package+' v'+o.version+' · '+(o.region||'总部'):'')));
    for(const ref of h.citations||[]){const d=ref.document;c.append(node('blockquote',ref.excerpt+' · '+(d?(d.path+' · '+d.revision+' · '+d.start_line+'–'+d.end_line):('来源 '+ref.source+' · 字节 '+ref.start+'–'+ref.end))));}n.append(c);}
});
