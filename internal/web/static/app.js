'use strict';
const $ = id => document.getElementById(id);
const text = (id, value) => { $(id).textContent = value; };
const titles = {overview:'运行概览', swarms:'Swarm 列表', abuse:'防滥用'};
const reasons = {
  no_self:'请求自身',not_connected:'目标未连接',no_support:'目标不支持打洞',no_such_peer:'无此节点',
  invalid_target:'无效目标',rate_limited_src:'请求方限流',rate_limited_dst:'目标方限流',
  rate_limited_global:'全局限流',rate_limited_swarm:'Swarm 限流',backpressure:'发送队列已满',
  unexpected_piece:'发送分片',unexpected_request:'请求分片',invalid_handshake:'握手无效',
  handshake_timeout:'握手超时',bogon_target:'保留地址',pex_flood:'PeX 超限',holepunch_flood:'打洞超限',
  reconnect_flood:'连接超限',invalid_holepunch:'无效打洞消息'
};
let page = 'overview', swarms = [], token = '', busy = false, selected = '', samples = [];
const node = (tag, value, cls) => {
  const el = document.createElement(tag);
  if (value !== undefined) el.textContent = value;
  if (cls) el.className = cls;
  return el;
};
const time = d => new Date(d).toLocaleTimeString('zh-CN',{hour12:false});
function duration(s) {
  s = Math.max(0, Math.floor(s));
  if (s >= 86400) return Math.floor(s/86400)+' 天 '+Math.floor(s%86400/3600)+' 小时';
  if (s >= 3600) return Math.floor(s/3600)+' 小时 '+Math.floor(s%3600/60)+' 分';
  if (s >= 60) return Math.floor(s/60)+' 分 '+s%60+' 秒';
  return s+' 秒';
}
async function api(path) {
  const res = await fetch('/api/v1/'+path,{headers:token ? {Authorization:'Bearer '+token} : {},signal:AbortSignal.timeout(8000)});
  if (res.status === 401 && res.headers.get('WWW-Authenticate') === 'Bearer') {
    if (!$('auth').open) $('auth').showModal();
    text('authError',token ? '令牌无效，请重新输入。' : '');
    throw Error('需要授权');
  }
  if (!res.ok) throw Error(res.status === 404 ? 'Swarm 已结束' : '请求失败 · '+res.status);
  return res.json();
}
function rows(id, list, empty) {
  const root = $(id);
  root.replaceChildren();
  if (!list.length) root.append(node('div',empty,'empty'));
  for (const [key,value,cls] of list) {
    const row = node('div',undefined,'row item');
    row.append(node('span',key),node('span',value,cls));
    root.append(row);
  }
}
function distribution(data,prefix) {
  return Object.entries(data).filter(([k])=>k.startsWith(prefix) && k!==prefix+'success')
    .map(([k,v])=>[reasons[k.slice(prefix.length)] || k.slice(prefix.length),v]).sort((a,b)=>b[1]-a[1]);
}
function table(root, headings, entries, empty) {
  root.replaceChildren();
  if (!entries.length) { root.append(node('div',empty,'empty')); return; }
  const scroll=node('div',undefined,'scroll'), table=node('table'), head=table.createTHead().insertRow();
  headings.forEach(h=>head.append(node('th',h)));
  const body=table.createTBody();
  entries.forEach(values=>{
    const row=body.insertRow();
    values.forEach(value=>row.insertCell().append(value instanceof Node ? value : String(value)));
  });
  scroll.append(table);root.append(scroll);
}
function chart() {
  const canvas=$('chart'), w=canvas.clientWidth, h=canvas.clientHeight;
  if (!w || !h) return;
  const dpr=devicePixelRatio || 1;
  canvas.width=w*dpr;canvas.height=h*dpr;
  const ctx=canvas.getContext('2d');ctx.scale(dpr,dpr);
  const end=Date.now(), left=35, right=w-17, bottom=h-26;
  const top=Math.max(1, Math.ceil(Math.max(...samples.flatMap(p=>[p.ok,p.fail]))));
  const x=t=>right-(end-t)/300000*(right-left), y=v=>bottom-(bottom-10)*v/top;
  ctx.font='11px system-ui';ctx.fillStyle='#65788b';ctx.textAlign='right';
  for(let i=0;i<=4;i++){
    const v=top*i/4;
    ctx.fillText(v,left-9,y(v)+4);
    ctx.beginPath();ctx.moveTo(left,y(v));ctx.lineTo(right,y(v));ctx.strokeStyle='#e6ecf2';ctx.stroke();
  }
  ctx.textAlign='center';
  for(let i=0;i<=5;i++)ctx.fillText(i?'-'+i+'m':'现在',x(end-i*60000),h-4);
  for(const [key,color] of [['fail','#e49148'],['ok','#0e9b80']]){
    if (!samples.length) continue;
    ctx.beginPath();
    samples.forEach(p=>ctx.lineTo(x(p.at),y(p[key])));
    ctx.strokeStyle=color;ctx.lineWidth=2;ctx.stroke();
    const last=samples.at(-1);
    ctx.beginPath();ctx.arc(x(last.at),y(last[key]),3,0,Math.PI*2);ctx.fillStyle=color;ctx.fill();
  }
}
function overview(d) {
  const ok=d.totals['holepunch_relays/success'] || 0;
  const errors=distribution(d.totals,'holepunch_relays/');
  const fail=errors.reduce((n,item)=>n+item[1],0);
  text('port',d.port);text('ns',d.swarms);text('nsSub','上限 '+d.max_swarms);
  text('np',d.peers);text('npSub','TCP '+d.tcp+'  ·  uTP '+d.utp);
  text('nh',d.peers ? Math.round(d.holepunch/d.peers*100)+'%' : '—');
  text('nhSub',d.holepunch+' 个节点支持打洞');
  text('nr',ok.toLocaleString());text('nrSub','未中继 '+fail.toLocaleString()+' 次');
  const at=Date.now(),last=samples.at(-1), delta=last ? (at-last.at)/1000 : 0;
  if (!last || delta>=1) {
    samples.push({at,ok:delta?Math.max(0,(ok-last.total)/delta):0,fail:delta?Math.max(0,(fail-last.missed)/delta):0,total:ok,missed:fail});
    samples=samples.filter(p=>at-p.at<300000);
  }
  text('rate',samples.at(-1).ok.toFixed(2)+' 次/秒');
  chart();
  $('resources').replaceChildren();
  for(const [label,used,max,unit] of [
    ['Swarm',d.swarms,d.max_swarms,''],['连接',d.connections,d.max_connections,''],
    ['并发拨号',d.dials,d.max_dials,''],['堆内存',d.heap_mb.toFixed(1),d.max_memory_mb,' MB']
  ]){
    const meter=node('div',undefined,'meter'), line=node('div',undefined,'row');
    line.append(node('span',label),node('small',used+(max?' / '+max+unit:unit+' · 无上限')));
    const bar=node('progress');bar.max=max||1;bar.value=max?used:0;bar.setAttribute('aria-label',label);
    meter.append(line,bar);$('resources').append(meter);
  }
  text('nodes',d.dht_enabled?'DHT 节点  '+d.dht_nodes:'DHT 已关闭');
  rows('trackers',Object.entries(d.trackers).map(([k,v])=>[k,v==='success'?'上报成功':'上报失败',v==='success'?'good':'']),
    d.tracker_enabled?'等待首次 Tracker 上报':'Tracker 已关闭');
  rows('errors',errors,'暂无未中继记录');
}
function list() {
  const q=$('filter').value.trim().toLowerCase();
  text('listCount','活跃 Swarm · '+swarms.length);
  const entries=swarms.filter(s=>s.info_hash.includes(q)).map(s=>{
    const btn=node('button',s.info_hash,'hash');
    btn.onclick=()=>{selected=s.info_hash;$('detail').showModal();detail().catch(error=>text('details',error.message));};
    return [btn,s.online,s.holepunch,s.success,s.failed,time(s.created),time(s.last_activity),duration(s.ttl_seconds)];
  });
  table($('list'),['Info hash','在线','可打洞','成功','失败','创建','最后活动','剩余 TTL'],entries,q?'没有匹配的 Swarm':'暂无活跃 Swarm');
}
async function detail(){
  const hash=selected;
  const s=await api('swarms/'+hash);
  if(selected!==hash)return;
  const root=$('details'), peers=node('div');
  root.replaceChildren(node('p',s.info_hash,'hash'),node('p','入站 '+(s.peers||[]).filter(p=>p.direction==='inbound').length+' · 在线 '+s.online+' · 剩余 '+duration(s.ttl_seconds)),peers);
  table(peers,['地址','客户端','传输','方向','PeX','打洞'],(s.peers||[]).map(p=>[
    p.ip+(p.port?' · '+p.port:''),p.client||'未知',p.transport==='utp'?'uTP':'TCP',p.direction==='inbound'?'入站':'出站',p.pex?'支持':'—',p.holepunch?'支持':'—'
  ]),'暂无在线 Peer');
}
async function refresh(){
  if (busy || $('auth').open) return;
  busy=true;
  const active=page;
  try{
    const d=await api('overview');
    text('uptime','已运行 '+duration(d.uptime_seconds)+'　·　入站 '+d.inbound+'　出站 '+d.outbound);
    if(active==='overview'){
      overview(d);
      if(!$('previous').dataset.loaded){
        const p=await api('previous');$('previous').dataset.loaded='1';
        if(p && p.overview){
          $('previous').hidden=false;
          text('history',new Date(p.at).toLocaleString()+'　·　Swarm '+p.overview.swarms+'　·　Peer '+p.overview.peers+'　·　封禁 '+p.overview.bans);
        }
      }
    }else if(active==='swarms'){
      swarms=await api('swarms');list();
      if(selected)await detail().catch(err=>text('details',err.message));
    }else{
      const [bans,events]=await Promise.all([api('abuse/bans'),api('abuse/events')]);
      text('banCount','生效中的封禁 · '+bans.length);
      rows('breakdown',distribution(d.totals,'abuse_events/'),'暂无违规事件');
      table($('bans'),['地址','原因','剩余时间'],bans.map(b=>[b.ip,reasons[b.reason]||b.reason,duration((Date.parse(b.at)-Date.now())/1000)]),'暂无封禁');
      table($('events'),['时间','地址','原因'],events.map(e=>[new Date(e.at).toLocaleString(),e.ip,reasons[e.reason]||e.reason]),'暂无近期事件');
    }
    text('health','服务在线');$('health').classList.remove('warn');
    text('updated','更新于 '+time(Date.now()));$('notice').hidden=true;
  }catch(err){
    text('health','连接中断');$('health').classList.add('warn');
    text('notice',err.message+'，数据可能已过期。');$('notice').hidden=false;
  }finally{busy=false;if(active!==page)refresh();}
}
function nav(){
  const hash=location.hash.slice(1);
  page=Object.hasOwn(titles,hash)?hash:'overview';
  text('title',titles[page]);
  for(const id of Object.keys(titles)) $(id).hidden=id!==page;
  document.querySelectorAll('nav a').forEach(a=>a.classList.toggle('active',a.hash==='#'+page));
  refresh();
}
$('filter').oninput=list;
$('close').onclick=()=>$('detail').close();
$('detail').onclose=()=>{selected='';$('details').replaceChildren();};
$('auth').querySelector('form').onsubmit=e=>{
  e.preventDefault();token=$('token').value;$('token').value='';$('auth').close();refresh();
};
$('refresh').onclick=refresh;
window.addEventListener('resize',chart);
window.addEventListener('hashchange',nav);
setInterval(()=>{if(!document.hidden)refresh();},5000);
nav();
