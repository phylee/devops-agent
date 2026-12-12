import {scopedClient, StaleViewError} from "./view_scope";
declare global { interface Window { go:any;runtime:any } }
export {};
let viewEpoch=0,dialogEpoch=0;
const viewIdentity=()=>[viewEpoch,project?.Path||'',page,activeChat,newChat,showChats].join('|');
const api=()=>scopedClient(window.go.main.App,()=>viewIdentity()+'|'+dialogEpoch+'|'+dialog().open);
const isJenkinsCI=(ci:any)=>String(ci?.Provider||'').toLowerCase()==='jenkins'||(!ci?.Provider&&!!(ci?.URL||ci?.Job));
const el=<T extends HTMLElement=HTMLElement>(id:string)=>document.getElementById(id) as T;
const esc=(v:unknown)=>String(v??'').replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]!));
const val=(id:string)=>el<HTMLInputElement>(id).value;
const checked=(id:string)=>el<HTMLInputElement>(id).checked;
const field=(label:string,id:string,value='',type='text')=>`<label for="${id}">${label}</label><input id="${id}" type="${type}" value="${esc(value)}" autocapitalize="off" autocorrect="off">`;
const area=(label:string,id:string,value='',rows=4)=>`<label for="${id}">${label}</label><textarea id="${id}" rows="${rows}" autocapitalize="off" autocorrect="off">${esc(value)}</textarea>`;
const check=(label:string,id:string,on=false)=>`<label class="tick"><input id="${id}" type="checkbox" ${on?'checked':''}>${label}</label>`;
// secret 是凭据输入框：默认掩码显示，右侧按钮切换明文。值保存在本地 config/tokens.json。
const secret=(label:string,id:string,value='')=>`<label for="${id}">${label}</label><div class="fieldRow"><input id="${id}" type="password" value="${esc(value)}" autocomplete="off" autocapitalize="off" autocorrect="off" spellcheck="false"><button type="button" class="reveal" data-reveal="${id}">显示</button></div>`;
// picker 用隐藏 input 保存值，按钮展开页内选项列表。原生 <select> 依赖系统弹层，
// 在 WKWebView 里可能点开就消失，所以下拉统一改成页内列表。
const picker=(id:string,opts:any[],value:any='',attrs='')=>`<div class="picker"><input type="hidden" id="${id}" value="${esc(value)}" ${attrs}><button type="button" class="pickerButton" id="${id}_btn" aria-haspopup="listbox" aria-expanded="false"></button><div class="pickerList" role="listbox" hidden>${opts.map(o=>`<button type="button" role="option" class="pickerOption" data-value="${esc(o[0])}">${esc(o[1])}</button>`).join('')}</div></div>`;
function syncPicker(box:HTMLElement){
 const input=box.querySelector<HTMLInputElement>('input')!,button=box.querySelector<HTMLButtonElement>('.pickerButton')!;
 let label='';
 box.querySelectorAll<HTMLButtonElement>('.pickerOption').forEach(o=>{const on=o.dataset.value===input.value;o.setAttribute('aria-selected',String(on));if(on)label=o.textContent||''});
 button.textContent=label||'（未选择）';
}
// closePickers 收起所有展开的列表；点击落在某个 picker 内部时跳过它。
function closePickers(inside?:Element|null){document.querySelectorAll<HTMLElement>('.pickerList:not([hidden])').forEach(list=>{if(inside&&list.parentElement?.contains(inside))return;list.hidden=true;list.parentElement?.querySelector('.pickerButton')?.setAttribute('aria-expanded','false')})}
// hydratePickers 给新插入的 picker 接上点击和键盘行为。
function hydratePickers(root:ParentNode){
 root.querySelectorAll<HTMLElement>('.picker').forEach(box=>{
  if(box.dataset.ready)return;box.dataset.ready='1';
  const input=box.querySelector<HTMLInputElement>('input')!,button=box.querySelector<HTMLButtonElement>('.pickerButton')!,list=box.querySelector<HTMLElement>('.pickerList')!;
  const open=(on:boolean)=>{list.hidden=!on;button.setAttribute('aria-expanded',String(on))};
  button.onclick=()=>{const show=list.hidden;closePickers();open(show)};
  button.onkeydown=ev=>{if(ev.key==='ArrowDown'||ev.key==='ArrowUp'){ev.preventDefault();closePickers();open(true);(list.querySelector<HTMLElement>('[aria-selected=true]')||list.firstElementChild)?.focus()}};
  list.onkeydown=ev=>{if(ev.key==='Escape'){ev.preventDefault();open(false);button.focus()}else if(ev.key==='ArrowDown'||ev.key==='ArrowUp'){ev.preventDefault();const items=[...list.querySelectorAll<HTMLElement>('.pickerOption')];const i=items.indexOf(document.activeElement as HTMLElement);items[Math.max(0,Math.min(items.length-1,i+(ev.key==='ArrowDown'?1:-1)))]?.focus()}};
  list.onclick=ev=>{const o=(ev.target as Element).closest<HTMLButtonElement>('.pickerOption');if(!o)return;input.value=o.dataset.value||'';syncPicker(box);open(false);button.focus();input.dispatchEvent(new Event('change',{bubbles:true}))};
  syncPicker(box);
 });
}
const pre=(v:string)=>`<pre>${esc(v)}</pre>`;
const fmtTime=(v:string)=>{if(!v)return '';const d=new Date(v.replace(/\.(\d{3})\d+/,'.$1'));return isNaN(d.getTime())?v:d.toLocaleString()};
const dialog=()=>el<HTMLDialogElement>('dialog');
type Repo={path:string;project?:any;error?:string};
let sending=false;
const chatDrafts=new Map<string,string>();
let project:any=null,page='tasks',skills:any[]=[],servers:any[]=[],tasks:any[]=[],bindings:any[]=[],grants:any[]=[];
let activeChat='',newChat=false,showChats=false,refreshTimer:any;
let taskOffset=0,taskHasMore=false,archivedChats=false,currentTask:any=null,refreshSequence=0;
const incidentDrafts=new Map<string,string>();
let repos:Repo[]=[],active='',expanded=new Set<string>();
let actions=new Map<string,()=>unknown>(),serial=0;
function button(label:string,fn:()=>unknown,cls='',id=''){const k=String(++serial);const stamp=viewIdentity();actions.set(k,()=>{if(viewIdentity()!==stamp)return;return fn()});return `<button class="${cls}" data-act="${k}"${id?' id="'+id+'"':''}>${esc(label)}</button>`}
async function toggleFullscreen(){
 const rt=(window as any).runtime;
 try{
  if(rt?.WindowFullscreen){if(rt.WindowIsFullscreen&&await rt.WindowIsFullscreen())rt.WindowUnfullscreen?.();else rt.WindowFullscreen?.();return}
  if(document.fullscreenElement)await document.exitFullscreen();else await document.documentElement.requestFullscreen();
 }catch(e){report('当前窗口不支持全屏')}
}
function report(e:unknown){if(e instanceof StaleViewError)return;const msg=String(e);el('notice').hidden=false;el('notice').textContent=msg;if(dialog().open){el('dialogError')?.remove();const box=document.createElement('p');box.id='dialogError';box.className='danger';box.textContent=msg;el('dialogBody').prepend(box)}}
function modal(title:string,html:string){dialogEpoch++;const d=dialog();d.classList.remove('wide');el('dialogBody').innerHTML='<h2>'+esc(title)+'</h2>'+html;hydratePickers(el('dialogBody'));if(!d.open)d.showModal()}
function header(title:string,tools='',subtitle=''){return `<div class="top"><div class="heading"><h1>${title}</h1>${subtitle?'<p class="subtitle">'+esc(subtitle)+'</p>':''}</div><div class="actions">${tools}</div></div>`}
function empty(title:string,text:string,btn=''){return `<div class="empty"><h2>${title}</h2><p>${text}</p>${btn}</div>`}
let imeComposing=false,lastCompositionAt=0;
const markComposing=()=>{imeComposing=true;lastCompositionAt=Date.now()};
document.addEventListener('compositionstart',markComposing,true);
document.addEventListener('compositionupdate',markComposing,true);
document.addEventListener('compositionend',()=>{imeComposing=false;lastCompositionAt=Date.now()},true);
document.addEventListener('keydown',ev=>{const t=ev.target as HTMLElement;if(t?.id!=='goal'||ev.key!=='Enter'||ev.shiftKey||ev.isComposing||ev.keyCode===229)return;if(imeComposing&&Date.now()-lastCompositionAt<1500)return;ev.preventDefault();sendTask().catch(report)});
document.addEventListener('keydown',ev=>{if(ev.key==='F11'||(ev.metaKey&&ev.ctrlKey&&ev.key.toLowerCase()==='f')){ev.preventDefault();if(!imeComposing)toggleFullscreen().catch(report)}});
document.addEventListener('click',async ev=>{closePickers(ev.target as Element);const reveal=(ev.target as Element).closest<HTMLButtonElement>('button[data-reveal]');if(reveal){const input=el<HTMLInputElement>(reveal.dataset.reveal!);const show=input.type==='password';input.type=show?'text':'password';reveal.textContent=show?'隐藏':'显示';return}const b=(ev.target as Element).closest<HTMLButtonElement>('button[data-act],button[data-page],button[data-proj],button[data-remove],button[data-chat],button[data-toggle],#addProject');if(!b)return;
 try{el('notice').hidden=true;b.disabled=true;if(b.dataset.remove!==undefined)await removeProject(Number(b.dataset.remove));else if(b.dataset.toggle!==undefined)toggleProject(Number(b.dataset.toggle));else if(b.dataset.chat!==undefined){activeChat=b.dataset.chat;newChat=false;showChats=false;await render()}else if(b.id==='addProject')await pick();else if(b.dataset.page!==undefined&&b.dataset.proj!==undefined)await openPage(Number(b.dataset.proj),b.dataset.page);else if(b.dataset.proj!==undefined)await openProject(Number(b.dataset.proj));else if(b.dataset.page){page=b.dataset.page;await render()}else await actions.get(b.dataset.act!)?.()}catch(e){report(e)}finally{b.disabled=false}});
function storedRepos():string[]{const raw=localStorage.getItem('projects');if(raw){try{const v=JSON.parse(raw);if(Array.isArray(v))return v.filter(x=>typeof x==='string')}catch{}}const legacy=localStorage.getItem('project');return legacy?[legacy]:[]}
function saveRepos(){localStorage.setItem('projects',JSON.stringify(repos.map(r=>r.path)));if(active)localStorage.setItem('activeProject',active);else localStorage.removeItem('activeProject')}
function storedExpanded():string[]{const raw=localStorage.getItem('expandedProjects');if(!raw)return [];try{const v=JSON.parse(raw);return Array.isArray(v)?v.filter(x=>typeof x==='string'):[]}catch{return []}}
function saveExpanded(){localStorage.setItem('expandedProjects',JSON.stringify([...expanded]))}
function toggleProject(i:number){const r=repos[i];if(!r)return;if(expanded.has(r.path))expanded.delete(r.path);else expanded.add(r.path);saveExpanded();render().catch(report)}
async function resolveRepos(){repos=storedRepos().map(path=>({path}));await Promise.all(repos.map(async r=>{try{r.project=await api().Project(r.path)}catch(e){if(e instanceof StaleViewError)return;r.error=String(e)}}));const saved=localStorage.getItem('activeProject')||'';active=(repos.find(r=>r.path===saved&&r.project)||repos.find(r=>r.project))?.path||'';project=repos.find(r=>r.path===active)?.project||null;const savedExpanded=localStorage.getItem('expandedProjects');expanded=new Set(storedExpanded().filter(p=>repos.some(r=>r.path===p)));if(savedExpanded===null&&active)expanded.add(active);saveRepos();saveExpanded()}
function renderRepos(){
 el('projectList').innerHTML=repos.map((r,i)=>{
  const on=r.path===active,open=expanded.has(r.path);
  const nav='<nav class="subnav"><button data-proj="'+i+'" data-page="tasks">▤　任务工作台</button><button data-proj="'+i+'" data-page="build">⚒　构建</button><button data-proj="'+i+'" data-page="deploy">⇪　部署</button><button data-proj="'+i+'" data-page="pipeline">▷　流水线</button><button data-proj="'+i+'" data-page="ops">◎　运维</button><button data-proj="'+i+'" data-page="skills">◇　Skills</button><button data-proj="'+i+'" data-page="servers">⌘　MCP Servers</button></nav>';
  return '<div class="repo'+(on?' active':'')+(open?' open':'')+'"><div class="repoHead"><button class="caret" data-toggle="'+i+'" aria-expanded="'+open+'" aria-label="'+(open?'收起':'展开')+'" title="'+(open?'收起':'展开')+'">'+(open?'▾':'▸')+'</button><button class="project" data-proj="'+i+'" title="'+esc(r.path)+'">'+(r.project?'⌂　'+esc(r.path.split('/').pop()):'⚠　'+esc(r.path.split('/').pop()))+'</button><button class="remove" data-remove="'+i+'" title="从列表移除" aria-label="从列表移除">×</button></div>'+(open?nav:'')+'</div>'
 }).join('')
}
async function pick(){const p=await api().PickDirectory('添加项目');if(!p)return;const proj=await api().Project(p);const existing=repos.find(r=>r.path===proj.Path);if(existing){existing.project=proj;existing.error=undefined}else repos.push({path:proj.Path,project:proj});active=proj.Path;project=proj;activeChat='';newChat=false;showChats=false;expanded.add(proj.Path);saveRepos();saveExpanded();await render()}
async function openProject(i:number){
 viewEpoch++;el('view').innerHTML='<p>正在读取…</p>';taskOffset=0;archivedChats=false;
 const r=repos[i];if(!r)return;
 if(!r.project){try{r.project=await api().Project(r.path);r.error=undefined}catch(e){if(e instanceof StaleViewError)return;r.error=String(e)}}
 if(!r.project){report(r.error||'无法打开仓库');await render();return}
 // 点击已展开的活动项目名 = 折叠；其他情况选中并展开。
 if(active===r.path&&expanded.has(r.path)){expanded.delete(r.path);saveExpanded();await render();return}
 if(active!==r.path){active=r.path;activeChat='';newChat=false;showChats=false}
 project=r.project;expanded.add(r.path);saveRepos();saveExpanded();await render()
}
async function openPage(i:number,p:string){
 viewEpoch++;el('view').innerHTML='<p>正在读取…</p>';taskOffset=0;archivedChats=false;
 const r=repos[i];if(!r)return;
 if(!r.project){try{r.project=await api().Project(r.path);r.error=undefined}catch(e){if(e instanceof StaleViewError)return;r.error=String(e)}}
 if(!r.project){report(r.error||'无法打开仓库');return}
 if(active!==r.path){active=r.path;project=r.project;activeChat='';newChat=false;showChats=false}
 expanded.add(r.path);page=p;saveRepos();saveExpanded();await render()
}
async function removeProject(i:number){const r=repos[i];if(!r)return;repos.splice(i,1);expanded.delete(r.path);if(active===r.path){active='';project=null;activeChat='';newChat=false;showChats=false;const next=repos.find(x=>x.project);if(next&&next.project){active=next.path;project=next.project;expanded.add(next.path)}}saveRepos();saveExpanded();await render()}
async function done(){dialogEpoch++;dialog().close();await render()}
async function render(){viewEpoch++;if(!dialog().open)actions.clear();const view=el('view');view.innerHTML='<p>正在读取…</p>';
 renderRepos();document.querySelectorAll('[data-page]').forEach(n=>{const node=n as HTMLElement;const owner=node.dataset.proj;const ownerActive=owner===undefined||repos[Number(owner)]?.path===active;node.classList.toggle('active',node.dataset.page===page&&ownerActive)});
 const needsProject:Record<string,string>={tasks:'任务工作台',build:'构建',deploy:'部署',pipeline:'流水线',ops:'运维'};
 if(!project&&needsProject[page]){const hint=page==='tasks'?'选择项目后，可与 Agent 连续对话并直接修改本地文件。':'选择项目后可使用构建、部署和运维功能。';view.innerHTML=header(needsProject[page])+empty('尚未选择项目目录',hint,button('添加项目',pick,'primary'));return}
 if(page==='tasks'){await tasksPage();return}
 if(page==='build'){await buildPage();return}if(page==='deploy'){await deployPage();return}if(page==='pipeline'){await pipelinePage();return}if(page==='ops'){await opsPage();return}if(page==='settings'){await settings();return}if(page==='skills'){await skillPage();return}if(page==='servers'){await serverPage();return}
}
async function settings(){
 const models=await api().Models(),s=await api().Settings();
 const list=models.length?models.map((m:any)=>`<article class="card"><div class="row"><div><b>${esc(m.Name||m.Model)}</b><br><small class="mono">${esc(m.Endpoint)} · ${esc(m.Model)}</small>${m.HasAPIKey?'<br><small>已保存 API Key</small>':''}</div><div class="actions">${m.ID===s.ModelID?'<span class="pill">使用中</span>':button('使用',async()=>{await api().ActivateModel(m.ID);await render()})}${button('编辑',()=>editModel(m))}${button('删除',()=>confirmAction('删除模型',m.Name||m.Model,async()=>{await api().RemoveModel(m.ID);await render()}))}</div></div></article>`).join(''):empty('还没有模型','添加一个兼容 OpenAI Chat Completions 的模型即可开始。');
 const budget='<article class="card"><h2>执行预算</h2><p>每个用户回合最多允许的工具调用次数。达到上限后可以回复“继续”，再获得一轮预算。</p><label for="maxSteps">每轮工具调用上限</label><div class="fieldRow"><input id="maxSteps" type="number" min="4" max="200" step="1" value="'+(s.MaxSteps||24)+'">'+button('保存',async()=>{const n=Number(val('maxSteps'));if(!Number.isInteger(n)||n<4||n>200){report('请输入 4 到 200 之间的整数');return}await api().SaveBudget(n);await render()},'primary')+button('恢复默认',async()=>{await api().SaveBudget(24);await render()})+'</div><small>默认 24，可设 4–200。数值越大，单轮能连续执行的工具越多，也越耗模型额度。</small></article>'
 el('view').innerHTML=header('设置')+list+'<div class="actions">'+button('＋ 添加模型',()=>editModel(null),'primary')+'</div>'+budget
}
function editModel(m:any){
 const hasKey=!!m?.HasAPIKey;
 modal(m?'编辑模型':'添加模型',field('名称','mname',m?.Name||'')+field('兼容 OpenAI 的 API 地址','endpoint',m?.Endpoint||'http://localhost:11434/v1')+'<label for="mkey">API Key</label><div class="fieldRow"><input id="mkey" type="password" autocomplete="new-password" autocapitalize="off" autocorrect="off" spellcheck="false" placeholder="'+(hasKey?'*'.repeat(48):'输入该模型的 API Key')+'">'+(hasKey?'<button id="toggleKey">显示</button><button id="copyKey">复制</button>':'')+'</div>'+(hasKey?'<small>已保存，留空保留原 Key</small>':'')+'<label for="model">模型名称</label><div class="fieldRow"><input id="model" autocapitalize="off" autocorrect="off" value="'+esc(m?.Model||'')+'"><button id="fetchModels">获取列表</button></div><div id="modelOptions" hidden><label id="modelOptionsLabel">端点上的模型</label><div id="modelList" class="modelList"></div></div>'+button('保存',async()=>{await api().SaveModel({ID:m?.ID||'',Name:val('mname'),Endpoint:val('endpoint'),Model:val('model')},val('mkey'),false);await done()},'primary'))
 if(hasKey){
  const input=el<HTMLInputElement>('mkey'),toggle=el<HTMLButtonElement>('toggleKey'),copy=el<HTMLButtonElement>('copyKey');
  let shown=false;
  toggle.onclick=async()=>{
   try{
    if(!shown){const secret=await api().ModelKey(m.ID);input.type='text';input.value=secret;shown=true;toggle.textContent='隐藏'}
    else{input.type='password';input.value='';shown=false;toggle.textContent='显示'}
   }catch(e){report(e)}
  };
  copy.onclick=async()=>{
   try{
    const secret=input.value||await api().ModelKey(m.ID);
    await copyText(secret);
    copy.textContent='已复制';
    setTimeout(()=>{copy.textContent='复制'},1500);
   }catch(e){report(e)}
  };
 }
 el<HTMLButtonElement>('fetchModels').onclick=async()=>{
  const btn=el<HTMLButtonElement>('fetchModels');
  el('dialogError')?.remove();
  if(typeof api().ModelList!=='function'){report('当前客户端没有“获取模型列表”接口，请重启调试客户端或重新安装');return}
  if(!hasKey&&!val('mkey').trim()){report('请先填写 API Key，再获取模型列表');return}
  btn.disabled=true;btn.textContent='获取中…';
  try{
   const list=await api().ModelList(val('endpoint'),m?.ID||'',val('mkey'));
   if(!list.length){report('端点没有返回模型');return}
   el('modelOptions').hidden=false;
   el('modelOptionsLabel').textContent='端点上的模型（'+list.length+'），点选填入';
   el('modelOptions').scrollIntoView({block:'nearest'});
   el('modelList').innerHTML=list.map((id:string)=>button(id,()=>{el<HTMLInputElement>('model').value=id})).join('');
  }catch(e){report(e)}
  finally{btn.disabled=false;btn.textContent='获取列表'}
 }
}
async function copyText(text:string){try{await navigator.clipboard.writeText(text);return}catch{}const ta=document.createElement('textarea');ta.value=text;ta.style.position='fixed';ta.style.opacity='0';document.body.appendChild(ta);ta.select();document.execCommand('copy');ta.remove()}
function firstLine(text:string,n=80){const line=String(text||'').split('\n')[0].trim();return line.length>n?line.slice(0,n)+'…':line}
function firstUser(t:any){if(t?.Title)return t.Title;const m=(t?.Messages||[]).find((x:any)=>x.Role==='user');return m?.Text||t?.Goal||''}
function when(iso:string){if(!iso)return '';const t=new Date(iso).getTime();if(!Number.isFinite(t))return '';const d=Date.now()-t;if(d<60000)return '刚刚';if(d<3600000)return Math.floor(d/60000)+' 分钟前';if(d<86400000)return Math.floor(d/3600000)+' 小时前';const date=new Date(t);return (date.getMonth()+1)+'月'+date.getDate()+'日'}
function clock(iso:string){return iso?new Date(iso).toLocaleTimeString([], {hour:'2-digit',minute:'2-digit'}):''}
function statusLabel(s:string){if(s==='就绪')return '已完成';if(s==='运行中')return '正在处理';if(s==='待恢复')return '待继续';return s}
function statusClass(s:string){if(s==='运行中')return 'run';if(s==='失败')return 'err';if(s==='待恢复')return 'warn';if(s==='已取消')return 'muted';return 'ok'}
function inlineMd(s:string):string{const codes:string[]=[];s=s.replace(/`([^`\n]+)`/g,(_all:any,code:any)=>{codes.push('<code>'+code+'</code>');return '\u0001C'+(codes.length-1)+'\u0001'});s=s.replace(/\*\*([^*\n]+)\*\*/g,'<strong>$1</strong>').replace(/\[([^\]]+)\]\((https?:\/\/[^)\s]+)\)/g,'<a href="$2" target="_blank" rel="noreferrer">$1</a>');return s.replace(/\u0001C(\d+)\u0001/g,(_all:any,i:any)=>codes[Number(i)])}
function md(src:string):string{
 const blocks:string[]=[];
 let text=String(src||'').replace(/```([^\n`]*)\n([\s\S]*?)```/g,(_all:any,lang:any,code:any)=>{const label=String(lang||'').trim();blocks.push('<pre class="codeBlock">'+(label?'<span class="codeLang">'+esc(label)+'</span>':'')+'<code>'+esc(String(code).replace(/\n$/,''))+'</code></pre>');return '\u0000B'+(blocks.length-1)+'\u0000'});
 text=esc(text);
 const lines=text.split('\n'),out:string[]=[];let list:'ul'|'ol'|''='';
 const close=()=>{if(list){out.push('</'+list+'>');list=''}};
 for(const line of lines){
  const bm=line.match(/^\u0000B(\d+)\u0000$/);
  if(bm){close();out.push(blocks[Number(bm[1])]);continue}
  const t=line.trim();
  if(!t){close();continue}
  if(/^###\s+/.test(t)){close();out.push('<h3>'+inlineMd(t.replace(/^###\s+/,''))+'</h3>');continue}
  if(/^##\s+/.test(t)){close();out.push('<h2>'+inlineMd(t.replace(/^##\s+/,''))+'</h2>');continue}
  if(/^#\s+/.test(t)){close();out.push('<h1>'+inlineMd(t.replace(/^#\s+/,''))+'</h1>');continue}
  if(/^[-*]\s+/.test(t)){if(list!=='ul'){close();out.push('<ul>');list='ul'}out.push('<li>'+inlineMd(t.replace(/^[-*]\s+/,''))+'</li>');continue}
  if(/^\d+\.\s+/.test(t)){if(list!=='ol'){close();out.push('<ol>');list='ol'}out.push('<li>'+inlineMd(t.replace(/^\d+\.\s+/,''))+'</li>');continue}
  if(/^&gt;\s?/.test(t)){close();out.push('<blockquote>'+inlineMd(t.replace(/^&gt;\s?/,''))+'</blockquote>');continue}
  close();out.push('<p>'+inlineMd(t)+'</p>');
 }
 close();
 return out.join('');
}
function stepName(k:string){const m:any={read:'Read',write:'Write',edit:'Edit',tree:'Tree',list:'List',search:'Search',delete:'Delete',skill:'Skill',tool:'MCP'};return m[k]||k||'Step'}
function stepBase(s:any):string{return '<span class="stepMark">⏺</span><span class="stepLine"><b>'+esc(stepName(s.Kind))+'</b>(<code>'+esc(s.Target||'')+'</code>)</span>'}
function stepHtml(s:any,expand=false):string{
 const base=stepBase(s)+(s.Detail?'<span class="stepDetail">'+esc(s.Detail)+'</span>':'');
 const body=(s.Input?'<div class="toolField"><span>参数</span><pre>'+esc(s.Input)+'</pre></div>':'')+(s.Output?'<div class="toolField"><span>输出</span><pre>'+esc(s.Output)+'</pre></div>':'')+(s.Error?'<div class="toolField"><span>错误</span><pre class="danger">'+esc(s.Error)+'</pre></div>':'');
 if(!body)return '<div class="step">'+base+'</div>';
 const hint=s.Error?'<span class="stepHint err">失败</span>':s.Kind==='tool'&&!s.Output?'<span class="stepHint">调用中</span>':'<span class="stepHint">结果</span>';
 return '<details class="toolStep"'+(expand?' open':'')+'><summary>'+base+hint+'</summary><div class="toolBody">'+body+'</div></details>';
}
function stepsHtml(steps:any[],open:boolean,force=false,live=false):string{
 if(!steps||!steps.length)return '';
 const tools=steps.filter((s:any)=>s.Kind==='tool').length;
 const label='执行过程 · '+steps.length+' 步'+(tools?'（'+tools+' 个工具调用）':'');
 return '<details class="steps"'+(force||(open&&steps.length<=5)?' open':'')+'><summary>'+label+'</summary><div class="stepList">'+steps.map((s:any,i:number)=>stepHtml(s,live&&i===steps.length-1)).join('')+'</div></details>';
}
function messageHtml(m:any,latest=false,task:any=null,index=0){
 const agent=m.Role!=='user';
 const files=m.Files?.length?'<div class="changed"><span class="changedLabel">改动 '+m.Files.length+' 个文件</span>'+m.Files.map((f:string)=>'<span class="fileChip" title="'+esc(f)+'">▤ '+esc(f)+'</span>').join('')+'</div>':'';
 if(agent)return '<div class="msgRow agent"><span class="avatar" aria-hidden="true">⌁</span><div class="agentBody"><div class="msgHead"><b>Agent</b><small>'+esc(clock(m.At))+'</small></div>'+(m.StepsCount?button('查看执行过程 · '+m.StepsCount+' 步',()=>showMessageSteps(task.Project,task.ID,index)):stepsHtml(m.Steps,latest))+'<div class="md">'+md(m.Text)+'</div>'+files+'</div></div>';
 return '<div class="msgRow user"><div class="msg user"><p>'+esc(m.Text)+'</p>'+files+'<div class="msgFoot"><small>'+esc(clock(m.At))+'</small></div></div></div>';
}
function chatEmpty(){return '<div class="chatEmpty"><div class="emptyIcon">⌁</div><h2>开始新的对话</h2><p>多个会话可同时读取和修改项目文件。新建会话不会中断已有任务。</p><div class="suggestions">'+button('解释仓库结构',()=>suggest('解释这个仓库的结构和入口文件'),'chip')+button('找 TODO 并修一个',()=>suggest('找出代码里的 TODO，选一个简单的修掉'),'chip')+button('补一个单元测试',()=>suggest('给核心函数补一个单元测试'),'chip')+'</div></div>'}
function liveStepsHtml(steps:any[],running:boolean){const label=running?'正在执行':'执行已停止';return '<div class="msgRow agent"><span class="avatar" aria-hidden="true">⌁</span><div class="agentBody liveSteps"><div class="msgHead"><b>Agent</b><small>'+label+'</small></div>'+stepsHtml(steps,true,true,true)+(running?'<div class="liveHint"><span class="dots"><i></i><i></i><i></i></span>正在处理…</div>':'')+'</div></div>'}
function threadMessages(t:any){const msgs=t.Messages||[];const parts=msgs.map((m:any,i:number)=>messageHtml(m,i===msgs.length-1,t,i));const live=t.LiveSteps||[];if(live.length)parts.push(liveStepsHtml(live,t.Status==='运行中'));if(t.Status==='运行中'&&!live.length)parts.push('<div class="msgRow agent"><span class="avatar" aria-hidden="true">⌁</span><div class="typingLine"><span class="dots"><i></i><i></i><i></i></span><small>正在处理…</small></div></div>');return parts.join('')||chatEmpty()}
function threadStatus(t:any){const running=t.Status==='运行中';const msgs=t.Messages||[];const pending=msgs.length>0&&msgs[msgs.length-1].Role==='user';const resume=!t.ArchivedAt&&!running&&(pending||['失败','已取消','待恢复'].includes(t.Status));const action=running?button('取消',async()=>{await api().Cancel(t.ID);await render()}):resume?button('继续',async()=>{await api().Resume(t.ID);await render()}):'';return '<div class="runState"><span class="dot '+statusClass(t.Status)+'"></span><span class="runLabel">'+esc(statusLabel(t.Status))+'</span>'+(t.Skill?'<span class="pill">Skill · '+esc(t.Skill)+'</span>':'')+'</div>'+(action?'<div class="actions">'+action+'</div>':'')+(t.Problem?'<p class="danger">'+esc(t.Problem)+'</p>':'')}
function composer(running=false,fresh=false){const placeholder=running?'等待本轮完成…':fresh?'描述要改什么，例如：给订单查询增加分页':'继续描述要改什么，例如：把分页默认值改成 20';return '<div class="composer"><div class="composerBox"><textarea id="goal" rows="2" autocomplete="off" autocorrect="off" autocapitalize="off" spellcheck="false" placeholder="'+placeholder+'"></textarea><div class="composerBar"><small>'+(running?'Agent 正在处理…':'Enter 发送 · Shift+Enter 换行 · 直接修改本地文件')+'</small>'+button('发送',sendTask,'primary send','sendBtn')+'</div></div></div>'}
function plainPreview(text:string){return String(text||'').replace(/```[\s\S]*?```/g,'…').replace(/[#*_>`]/g,'').replace(/\s+/g,' ').trim()}
function chatItem(t:any){const first=firstUser(t)||'未命名会话';const preview=t.Status==='运行中'?'Agent 正在处理…':t.Problem||t.Preview||'等待回复';return '<button class="chatItem" data-chat="'+t.ID+'"><span class="chatMain"><span class="chatHead"><b>'+esc(firstLine(first,64))+'</b><span class="pill '+statusClass(t.Status)+'">'+esc(statusLabel(t.Status))+'</span></span><span class="chatPreview">'+esc(firstLine(preview,110))+'</span><span class="chatMeta">'+esc(when(t.Updated))+' · '+t.MessageCount+' 条消息</span></span><span class="chatChevron">›</span></button>'}
function taskListControls(){return '<div class="actions">'+button(archivedChats?'查看活跃会话':'查看归档',()=>{archivedChats=!archivedChats;taskOffset=0;activeChat='';showChats=true;newChat=false;return render()})+(taskOffset?button('上一页',()=>{taskOffset=Math.max(0,taskOffset-30);return render()}):'')+(taskHasMore?button('下一页',()=>{taskOffset+=30;return render()}):'')+'</div>'+(archivedChats?'<small>归档超过 30 天的会话会在应用启动时清理，待恢复会话除外。</small>':'')}
function taskActions(t:any){const path=t.Project,id=t.ID;return button(t.ArchivedAt?'恢复会话':'归档',async()=>{await api().ArchiveTask(path,id,!t.ArchivedAt);activeChat='';showChats=true;await render()})+button('删除会话',()=>confirmAction('删除会话','永久删除该会话及执行记录，不会删除项目文件。',async()=>{await api().DeleteTask(path,id);activeChat='';showChats=true}))}
async function showMessageSteps(path:string,id:string,index:number){const steps=await api().MessageSteps(path,id,index);modal('执行过程',stepsHtml(steps,true,true))}
function suggest(text:string){const g=el<HTMLTextAreaElement>('goal');if(g){g.value=text;g.focus();g.dispatchEvent(new Event('input'))}}
function bindComposer(){const g=el<HTMLTextAreaElement>('goal');if(!g)return;const draftKey=project.Path+'|'+(activeChat||'new');g.value=chatDrafts.get(draftKey)||'';let composing=false;const fit=()=>{g.style.height='auto';g.style.height=Math.min(g.scrollHeight,180)+'px'};g.addEventListener('compositionstart',()=>{composing=true});g.addEventListener('compositionend',()=>{composing=false;fit()});g.addEventListener('input',ev=>{chatDrafts.set(draftKey,g.value);if(!(ev as InputEvent).isComposing)imeComposing=false;if(!composing)fit()});fit();if(newChat)requestAnimationFrame(()=>g.focus())}
function scrollThread(){const box=el('chatThread');if(box)box.scrollTop=box.scrollHeight}
async function tasksPage(){
 const path=project.Path;
 const result=await api().TaskSummaries(path,archivedChats,taskOffset);
 tasks=result.Items;taskHasMore=result.HasMore;
 if(!newChat&&!showChats&&!activeChat&&tasks.length)activeChat=tasks[0].ID;
 const current=activeChat&&!newChat&&!showChats?await api().TaskView(path,activeChat):null;currentTask=current;
 const view=el('view');
 if(!newChat&&!showChats&&current){
  const count=(current.Messages||[]).length;view.innerHTML='<div class="chatPage">'+header('任务工作台',button('＋ 新对话',()=>{newChat=true;activeChat='';showChats=false;return render()},'primary')+button('会话列表',()=>{showChats=true;newChat=false;return render()})+taskActions(current),count+' 条消息 · '+when(current.Updated)+'更新')+'<div class="thread" id="chatThread">'+threadMessages(current)+'</div><div id="runBar" class="runBar">'+threadStatus(current)+'</div>'+(current.ArchivedAt?'<p>恢复归档后可继续对话。</p>':composer(current.Status==='运行中'))+'</div>';
 }else if(!newChat&&(showChats||tasks.length)){
  showChats=true;
  const body=tasks.length?'<div class="chatList"><div class="listMeta">最近对话 · '+tasks.length+'</div>'+tasks.map(chatItem).join('')+'</div>':empty('还没有对话','从一个目标开始，Agent 会直接读写本地文件并持续记住上下文。');
  view.innerHTML='<div class="chatPage">'+header('任务工作台',button('＋ 新对话',()=>{newChat=true;activeChat='';showChats=false;return render()},'primary'),'本页会话 · '+tasks.filter(t=>t.Status==='运行中').length+' 个正在执行')+taskListControls()+'<div class="thread list" id="chatThread">'+body+'</div></div>';
 }else{
  view.innerHTML='<div class="chatPage">'+header('任务工作台',button('会话列表',()=>{showChats=true;newChat=false;return render()}),'新对话')+'<div class="thread" id="chatThread">'+chatEmpty()+'</div>'+composer(false,true)+'</div>';
 }
 bindComposer();const send=el<HTMLButtonElement>('sendBtn');if(send)send.disabled=!!current&&current.Status==='运行中'&&!newChat;
 if(!showChats)scrollThread();
}
async function sendTask(){
 if(!project){report('请先选择项目');return}
 if(sending||currentTask?.Status==='运行中'&&!newChat)return;
 const box=el<HTMLTextAreaElement>('goal');if(!box)return;const goal=box.value.trim();if(!goal){report('先描述要改什么');return}
 const path=project.Path,id=activeChat,stamp=viewIdentity(),draftKey=path+'|'+(id||'new'),incident=incidentDrafts.get(path)||'';
 sending=true;box.value='';box.style.height='';chatDrafts.delete(draftKey);
 try{
  // The mutation belongs to the captured project/session even if navigation occurs.
  const created=id?(await window.go.main.App.Send(id,goal),id):await window.go.main.App.Create({Project:path,Goal:goal,Files:[],Skill:'',IncludeChanges:false,IncidentID:incident});
  if(!id)incidentDrafts.delete(path);
  if(viewIdentity()!==stamp)return;
  activeChat=created;newChat=false;showChats=false;archivedChats=false;await render();el<HTMLTextAreaElement>('goal')?.focus();
 }catch(e){if(!(e instanceof StaleViewError)){chatDrafts.set(draftKey,goal);if(viewIdentity()===stamp){box.value=goal;box.dispatchEvent(new Event('input'))}}throw e}finally{sending=false}
}
async function startTask(goal:string,incidentID=''){const path=project.Path;dialogEpoch++;dialog().close();page='tasks';newChat=true;activeChat='';showChats=false;incidentDrafts.set(path,incidentID);chatDrafts.set(path+'|new',goal);await render();el<HTMLTextAreaElement>('goal')?.focus()}
function pruneActions(){const live=new Set(Array.from(document.querySelectorAll<HTMLButtonElement>('button[data-act]'),b=>b.dataset.act));for(const key of actions.keys())if(!live.has(key))actions.delete(key)}
async function refreshMsgs(){
 if(page!=='tasks'||!project||dialog().open)return;
 const seq=++refreshSequence,path=project.Path;
 if(showChats){await render();return}
 if(newChat||!activeChat)return;
 const t=await api().TaskView(path,activeChat);if(seq!==refreshSequence)return;currentTask=t;
 const box=el('chatThread');if(box){const stick=box.scrollHeight-box.scrollTop-box.clientHeight<100,top=box.scrollTop;box.innerHTML=threadMessages(t);box.scrollTop=stick?box.scrollHeight:top}
 const bar=el('runBar');if(bar)bar.innerHTML=threadStatus(t);
 const sendBtn=el<HTMLButtonElement>('sendBtn');if(sendBtn)sendBtn.disabled=t.Status==='运行中';
 const goal=el<HTMLTextAreaElement>('goal');if(goal&&!imeComposing)goal.placeholder=t.Status==='运行中'?'等待本轮完成…':'继续描述要改什么，例如：把分页默认值改成 20';
 pruneActions();
}
async function skillPage(){const projectPath=project?.Path;skills=await api().Skills();bindings=project?await api().Bindings(projectPath):[];const names=[...new Set(skills.map(s=>s.Name))];el('view').innerHTML=header('Skills',button('导入目录',async()=>{const p=await api().PickDirectory('选择 Skill 目录');if(p)editSkill(await api().PreviewSkill(p))})+button('＋ 新建',()=>editSkill(null),'primary'))+(names.length?names.map(name=>{const versions=skills.filter(s=>s.Name===name);const b=bindings.find(b=>b.Name===name);const s=versions.find(s=>s.Version===b?.Version)||versions[0];return `<article class="card"><div class="row"><h2>${esc(name)}</h2><span class="pill">${b?.Enabled?'项目已启用':'未启用'}</span></div><p>${esc(s.Description)}</p><div class="actions">${button('编辑',()=>editSkill(s))}${project?button('项目版本',()=>modal('选择项目版本',versions.map(v=>'<p>'+esc(v.Version.slice(0,12))+'　'+button('启用此版本',async()=>{await api().BindSkill(projectPath,name,v.Version,true);await done()})+'</p>').join(''))):''}${b?.Enabled?button('禁用',async()=>{await api().BindSkill(projectPath,name,b.Version,false);await render()}):''}${button('卸载',()=>confirmAction('卸载 '+name,'此操作会移除所有项目对此 Skill 的绑定。',()=>api().UninstallSkill(name)))}</div></article>`}).join(''):empty('尚未安装 Skill','导入含 SKILL.md 的目录，或直接创建项目工作说明。'))}
function editSkill(s:any){const text=s?.Document||'---\nname: my-skill\ndescription: 描述适用场景\n---\n\n';modal('编辑 Skill',area('SKILL.md','doc',text,13)+(s?.Assets?'<p>附件　'+esc(Object.keys(s.Assets).join('、')||'无')+'</p>':'')+button('预览版本',()=>{const doc=val('doc');const old=skills.find(v=>v.Name===s?.Name);modal('确认 Skill 版本',(old?'<details><summary>已安装版本</summary>'+pre(old.Document)+'</details>':'')+'<h3>待保存内容</h3>'+pre(doc)+button('保存版本',async()=>{await api().SaveSkill({Document:doc,Assets:s?.Assets||{}});await done()},'primary'))},'primary'))}
function confirmAction(title:string,text:string,fn:()=>Promise<unknown>){modal(title,'<p>'+esc(text)+'</p>'+button('确认',async()=>{await fn();await done()},'danger'))}
async function serverPage(){const projectPath=project?.Path;servers=await api().Servers();grants=project?await api().Grants(projectPath):[];el('view').innerHTML=header('MCP Servers',button('＋ 添加服务',()=>editServer(null),'primary'))+(servers.length?servers.map(s=>`<article class="card"><div class="row"><h2>${esc(s.Name)}</h2><span class="pill">${s.Connected?'已连接':'未连接'}</span></div><p class="mono">${esc(s.ID)} · ${esc(s.Transport==='stdio'?[s.Command,...s.Args||[]].join(' '):s.URL)}</p><div class="actions">${button(s.Connected?'重新连接':'测试并连接',async()=>{await api().Connect(s.ID);await render()})}${s.Connected?button('断开',async()=>{await api().Disconnect(s.ID);await render()}):''}${button('编辑',()=>editServer(s))}${button('移除',()=>confirmAction('移除服务',s.Name,()=>api().RemoveServer(s.ID)))}</div>${s.LastSuccess?'<small>最近连接　'+esc(new Date(s.LastSuccess).toLocaleString())+'</small>':''}${(s.Tools||[]).map((t:any)=>{const allowed=grants.some(g=>g.Server===s.ID&&g.Tool===t.Name&&g.Hash===t.Hash&&g.Version===s.Version);return '<details><summary>'+esc(t.Name)+(allowed?' · 已授权':'')+'</summary><p>'+esc(t.Description)+'</p>'+pre(JSON.stringify(t.Schema,null,2))+(project?button(allowed?'撤销项目授权':'授权给当前项目',async()=>{await api().Allow(projectPath,s.ID,t.Name,!allowed);await render()}):'')+'</details>'}).join('')}</article>`).join(''):empty('尚未配置 MCP Server','连接本地程序或远程服务，然后按项目选择允许调用的工具。'))}
function editServer(s:any){modal('MCP Server 配置',field('名称','sname',s?.Name)+'<label for="transport_btn">传输</label>'+picker('transport',[['stdio','本地 stdio'],['http','Streamable HTTP']],s?.Transport||'stdio')+'<div id="local">'+field('可执行文件绝对路径','cmd',s?.Command)+area('参数（每行一个）','argv',(s?.Args||[]).join('\n'),2)+field('工作目录','cwd',s?.Dir)+area('环境变量（JSON 对象）','env',JSON.stringify(s?.Env||{}),2)+area('敏感环境变量（JSON 对象，值按 Token 保存）','secretEnv',JSON.stringify(s?.Secrets||{}),2)+'</div><div id="http">'+field('服务地址','url',s?.URL)+secret('Bearer Token','mkey',s?.Token||'')+'</div>'+button('保存配置',async()=>{await api().SaveServer({ID:s?.ID||'',Name:val('sname'),Transport:val('transport'),Command:val('cmd'),Args:val('argv').split('\n').filter(Boolean),Dir:val('cwd'),Env:JSON.parse(val('env')),Secrets:JSON.parse(val('secretEnv')),URL:val('url'),Token:val('mkey')});await done()},'primary'));const switchTransport=()=>{el('http').hidden=val('transport')!=='http';el('local').hidden=val('transport')!=='stdio'};el<HTMLInputElement>('transport').onchange=switchTransport;switchTransport()}

function deployEnvForm(existing:any){const projectPath=project?.Path;
 const e=existing||{};
 modal(existing?'编辑部署环境':'新增部署环境',
  '<h3>环境名</h3>'+field('环境名','envName',e.Name||'')+
  '<h3>Kubernetes 连接</h3>'+field('kubeconfig 路径','envKubeconfig',e.Kubeconfig||'~/.kube/config')+button('选择文件',async()=>{const f=await api().PickFile('选择 kubeconfig');if(f)el<HTMLInputElement>('envKubeconfig').value=f})+field('Kube Context（留空使用 current-context）','envKubeContext',e.KubeContext||'')+button('读取 contexts',async()=>{const list=await api().KubeContexts(val('envKubeconfig'));el('envKubeTools').innerHTML=pre(list.length?list.join('\n'):'（kubeconfig 中没有 context）')})+button('测试连接',async()=>{const info=await api().TestKubeConfig(val('envKubeconfig'),val('envKubeContext'));el('envKubeTools').innerHTML=pre(['context  '+info.Context,'集群     '+info.Cluster,'版本     '+info.Version,'命名空间 '+((info.Namespaces||[]).join(' · ')||'（无读取权限）')].join('\n'))})+'<div id="envKubeTools"></div>'+
  '<h3>部署清单</h3>'+area('YAML 清单（每行一个相对项目根目录的路径）','envManifests',(e.Manifests||[]).join('\n'),4)+
  '<small>清单保存后，每次部署可选择镜像；留空则使用 YAML 中的镜像。多容器清单请指定要替换镜像的容器。</small>'+
  field('镜像替换容器名（单容器清单可留空）','envImageContainer',e.ImageContainer||'')+
  area('可选镜像（每行一个完整镜像引用，含 @sha256:…）','envImages',(e.Images||[]).join('\n'),3)+
  '<div class="actions">'+button('保存',async()=>{await saveDeployEnv(existing);await done()},'primary')+'</div>');
}
async function saveDeployEnv(existing:any){const projectPath=project?.Path;
 const p=await api().Platform(projectPath);
 const name=val('envName').trim();
 if(!name)throw '环境名不能为空';
 const edit={Name:name,ImageContainer:val('envImageContainer').trim(),Images:val('envImages').split('\n').map(x=>x.trim()).filter(Boolean),Kubeconfig:val('envKubeconfig').trim(),KubeContext:val('envKubeContext').trim(),Manifests:val('envManifests').split('\n').map((x:string)=>x.trim()).filter(Boolean)};
 const envs=(p.Environments||[]).slice();
 const oldName=existing?.Name;
 const idx=envs.findIndex((x:any)=>x.Name===oldName);
 if(oldName!==undefined&&idx>=0){envs[idx]={...envs[idx],...edit}}
 else{envs.push({...edit,Service:name,WindowMinutes:10})}
 await api().SavePlatform(projectPath,{...p,Environments:envs});
}
function deployEnvCard(e:any){
 const lines=['连接 '+((e.Kubeconfig||'默认'))+(e.KubeContext?' · '+e.KubeContext:''),
  (e.Namespace&&e.Workload)?'工作负载 '+e.Namespace+'/'+e.Workload+' · '+e.Container:'',
  e.Manifests&&e.Manifests.length?'清单 '+e.Manifests.join('、'):'',
  ''].filter(Boolean);
 return '<div class="card"><div class="row"><h3>'+esc(e.Name)+'</h3><span class="pill">'+esc(e.WorkloadKind||'')+'</span></div>'+pre(lines.join('\n'))+'<div class="actions">'+button('部署',()=>releasePreview(e.Name),'primary')+button('编辑',()=>deployEnvForm(e))+'</div></div>';
}
async function platformSettings(initial:any){const projectPath=project?.Path;
 const p=initial&&initial.Repository!==undefined?initial:await api().Platform(projectPath);
 const ci=p.CI||{};const provider=isJenkinsCI(ci)?'jenkins':'github';
 const repoFields='<h3>代码仓库</h3>'+field('GitHub 仓库（owner/repo）','repo',p.Repository||'')+secret('GitHub Token','githubKey',p.GitHubToken||'')+field('Job / 工作流文件名（如 build.yml）','ciWorkflow',ci.Workflow||'')+'<small>工作流需在 GitHub 启用 workflow_dispatch，脚本由 CI 平台维护。</small>';
 modal('CI 平台连接',
  '<label for="ciProvider_btn">CI 平台（只用于构建与流水线检查）</label>'+picker('ciProvider',[['github','GitHub Actions'],['jenkins','Jenkins']],provider)+
  '<div id="repoCI">'+(provider==='jenkins'?'':repoFields)+'</div>'+
  '<div id="jenkinsCI"><h3>Jenkins</h3>'+field('Jenkins 地址（如 https://ci.example.com/jenkins）','jenkinsUrl',ci.URL||'')+field('Job 名称 / 路径（如 team/service，多分支不含分支名）','jenkinsJob',ci.Job||'')+field('Jenkins 用户名（API Token 认证需要）','jenkinsUser',ci.User||'')+secret('API Token','jenkinsKey',ci.Token||'')+check('多分支 Pipeline（触发时按输入分支选择子作业）','jenkinsMultibranch',!!ci.Multibranch)+field('普通 Job 的分支参数名（须与 Jenkins 参数一致）','jenkinsBranchParam',ci.BranchParam||'BRANCH')+'</div>'+
  field('默认分支或 Tag','ciRef',ci.Ref||'main')+'<div class="actions">'+button('保存 CI 配置',async()=>{const provider=val('ciProvider');const github=provider==='github';await api().SavePlatform(projectPath,{...p,Repository:github?val('repo'):'',GitHubToken:github?val('githubKey'):'',CI:{Provider:provider,Workflow:github?val('ciWorkflow'):'',Ref:val('ciRef'),URL:val('jenkinsUrl'),Job:val('jenkinsJob'),User:val('jenkinsUser'),Token:val('jenkinsKey'),Multibranch:checked('jenkinsMultibranch'),BranchParam:val('jenkinsBranchParam')}});await done()},'primary')+'</div>');
 const sync=()=>{const jenkins=val('ciProvider')==='jenkins';el('jenkinsCI').hidden=!jenkins;const box=el('repoCI');if(jenkins){box.innerHTML='';box.hidden=true}else{if(!box.innerHTML.trim())box.innerHTML=repoFields;box.hidden=false}};
 el<HTMLInputElement>('ciProvider').onchange=sync;sync();
}
async function inspectBuild(input:string){const projectPath=project?.Path;
 const ci=await api().InspectCI(projectPath,input);
 modal('构建结果', '<div class="row"><h3>'+esc(ci.Run.name||ci.Run.display_title||input)+'</h3><span class="pill">'+esc(ci.Run.conclusion||ci.Run.status)+'</span></div>'+pre([ci.Run.head_sha,...ci.Notes||[],...ci.Failures||[],...(ci.Artifacts||[]).map((a:any)=>'制品：'+a.name)].join('\n'))+'<div class="actions">'+button('查看日志',()=>showBuildLogs(input))+button('刷新结果',()=>inspectBuild(input))+((ci.Failures||[]).some((f:string)=>f.includes('疑似基础设施故障'))?button('重试失败作业',()=>confirmAction('重试 CI 作业',ci.Run.head_sha,()=>api().RetryCI(projectPath,input,ci.Run.head_sha))):'')+button('创建修复任务',()=>startTask('排查流水线 '+ci.Run.html_url+'：'+(ci.Failures||[]).join('、')))+'</div>');
}
async function showBuildLogs(input:string){const projectPath=project?.Path;
 modal('构建日志','<p>正在读取 CI 日志…</p>');
 const logs=await api().BuildLogs(projectPath,input);
 modal('构建日志', '<div class="actions">'+button('刷新日志',()=>showBuildLogs(input))+'</div>'+(logs||[]).map((l:any)=>'<details open><summary>'+esc(l.Name)+'</summary>'+pre(l.Problem||l.Text||'暂无日志，构建可能尚未开始')+'</details>').join(''));dialog().classList.add('wide');
}
async function loadBuildRuns(){
 const path=project.Path;
 try{const runs=await api().BuildRuns(path);if(page!=='build'||project?.Path!==path)return;
 el('buildRuns').innerHTML=(runs||[]).length?(runs||[]).map((r:any)=>'<article class="buildRun"><div><b>'+esc(r.display_title||r.name||('#'+r.id))+'</b><small>'+esc(r.head_branch||'')+' · '+esc((r.created_at||r.updated_at)?fmtTime(r.created_at||r.updated_at):'#'+r.id)+'</small></div><span class="pill">'+esc(r.conclusion||r.status)+'</span><div class="actions">'+button('结果',()=>inspectBuild(r.html_url||String(r.id)))+button('日志',()=>showBuildLogs(r.html_url||String(r.id)))+'</div></article>').join(''):'<p>暂无构建记录，触发后点击刷新。</p>';
 }catch(e){if(e instanceof StaleViewError)return;if(el('buildRuns'))el('buildRuns').innerHTML='<p class="danger">'+esc(e)+'</p>'}
}
function triggerBuildDialog(projectPath:string,ci:any){
 let submitting=false;
 modal('触发构建',field('分支名','buildRef',ci.Ref||'main')+'<div class="actions">'+button('触发构建',async()=>{
  if(submitting)return;
  const ref=val('buildRef').trim();if(!ref)throw '请输入分支名';
  submitting=true;
  try{await api().TriggerBuild(projectPath,ref,{});
   modal('触发成功','<p>分支 '+esc(ref)+' 已提交，可在下方构建历史查看进度。</p>');
   // 先让成功提示停留片刻再关闭；期间用户若已关掉或换掉弹窗，就不再动它。
   const stamp=dialogEpoch;
   await new Promise(r=>setTimeout(r,1000));
   if(dialogEpoch===stamp&&dialog().open){dialogEpoch++;dialog().close()}
   await loadBuildRuns();
  }catch(e){submitting=false;throw e}
 },'primary')+'</div>');
}
async function buildPage(){const projectPath=project?.Path;
 const p=await api().Platform(projectPath),ci=p.CI||{},jenkins=isJenkinsCI(ci);
 const configured=jenkins?ci.URL&&ci.Job:p.Repository&&ci.Workflow;
 el('view').innerHTML=header('构建',button('CI 连接',()=>platformSettings(p))+button('触发构建',()=>configured?triggerBuildDialog(projectPath,ci):platformSettings(p),'primary'), '配置 CI 连接和 Job，输入分支即可触发构建。')+
 '<p>'+esc(configured?(jenkins?'Jenkins · '+ci.Job:'GitHub Actions · '+p.Repository+' / '+ci.Workflow):'尚未配置 CI 连接和 Job')+'</p>'+
 '<div class="row"><h2>构建历史</h2>'+button('刷新',loadBuildRuns)+'</div><div id="buildRuns" class="card"><p>正在读取…</p></div>';
 if(configured)await loadBuildRuns();else el('buildRuns').innerHTML='<p>先配置 CI 连接。</p>';
}
function releaseCard(r:any){
 const lines=[
  '工作负载 '+(r.Namespace||'')+'/'+(r.Workload||'')+' · '+(r.Container||''),
  '方式 '+(r.Mode||''),
  (r.Cluster||r.KubeContext)?'集群 '+(r.Cluster||'')+(r.KubeContext?' · '+r.KubeContext:''):'',
  '目标 '+(r.Image||r.Digest||''),
  '当前 '+(r.PreviousImage||r.Previous||'未知'),
  r.ManifestCommit?'清单提交 '+r.ManifestCommit:'',
  r.SourceSHA?'来源提交 '+r.SourceSHA:'',
  r.Started?'开始 '+fmtTime(r.Started):'',
  r.Finished?'完成 '+fmtTime(r.Finished):'',
  r.Problem||'',
 ...(r.Resources||[]).map((x:any)=>x.Resource+' · '+x.State+(x.Problem?' · '+x.Problem:''))
 ].filter(Boolean);
 return '<div class="card"><div class="row"><h3>'+esc(r.Environment)+' · '+esc(r.Kind)+'</h3><span class="pill">'+esc(r.State)+'</span></div>'+pre(lines.join('\n'))+button(r.State==='待授权'?'查看审批':'核对集群状态',async()=>{if(r.State==='待授权'){releaseApproval(r);return}const result=await api().VerifyRelease(r.ID);await render();modal('核对结果',pre(JSON.stringify(result,null,2)))} )+'</div>'
}
async function pipelinePage(){
 const path=project.Path,c=await api().Pipeline(path);
 const configure=()=>modal('流水线连接',
  field('触发流水线接口（POST）','pipelineTrigger',c.TriggerURL||'')+
  field('流水线历史列表接口（GET）','pipelineHistoryURL',c.HistoryURL||'')+
  secret('Bearer Token（可选，两个接口共用）','pipelineToken',c.Token||'')+
  '<small>远程接口使用 HTTPS。历史接口需返回 JSON 数组，或放在 data、items、list 字段中。</small><div class="actions">'+
  button('保存连接',async()=>{
   await api().SavePipeline(path,{TriggerURL:val('pipelineTrigger'),HistoryURL:val('pipelineHistoryURL'),Token:val('pipelineToken')});
   await done()
  },'primary')+'</div>');
 const trigger=()=>{
  let busy=false;
  modal('触发流水线',field('分支名（可选，留空使用服务端默认值）','pipelineBranch','')+
   button('确认触发',async()=>{
    if(busy)return;
    busy=true;
    try{await api().TriggerPipeline(path,val('pipelineBranch').trim())}
    catch(e){busy=false;throw e}
    el("notice").textContent="流水线请求已受理";el("notice").hidden=false;
    await done()
   },'primary'))
 };
 const ready=c.TriggerURL&&c.HistoryURL;
 el('view').innerHTML=header('流水线',button('流水线连接',configure)+(ready?button('触发流水线',trigger,'primary'):''))+
  (ready?'<div class="row"><h2>流水线历史</h2>'+button('刷新',render)+'</div><div class="card" id="pipelineRuns">正在读取…</div>':empty('尚未配置流水线','填写触发接口和历史列表接口后即可使用。',button('配置连接',configure,'primary')));
 if(!ready)return;
 try{
  const rows=await api().PipelineHistory(path);
  el('pipelineRuns').innerHTML=rows.map((r:any,i:number)=>{
   r=r||{};
   const title=r.name||r.title||r.display_name||'流水线';
   const meta=[r.branch||r.ref,r.created_at||r.createdAt||r.start_time].filter(Boolean).map(esc).join(' · ');
   return '<details><summary>'+esc(title)+' #'+esc(r.id??r.number??i+1)+'　'+esc(r.status||r.state||r.result||'')+'　'+meta+'</summary>'+pre(JSON.stringify(r,null,2))+'</details>'
  }).join('')||'<p>暂无流水线记录</p>'
 }catch(e){if(e instanceof StaleViewError)return;el('pipelineRuns').innerHTML='<p class="danger">'+esc(e)+'</p>'}
}
async function deployPage(){const projectPath=project?.Path;
 const p=await api().Platform(projectPath);const releases=await api().Releases(projectPath);
 const depEnvs=(p.Environments||[]).filter((e:any)=>e.Namespace||e.Workload||e.Container||(e.Manifests||[]).length);
 const releaseEnvs=(p.Environments||[]).filter((e:any)=>e.Namespace||e.Workload||e.Container||(e.Manifests||[]).length);
 el('view').innerHTML=header('部署',button('新增部署环境',()=>deployEnvForm(null),'primary'))+
 '<p class="subtitle">通过 kube-apiserver 发布或回退 Kubernetes 工作负载</p>'+
 (depEnvs.length?'<div class="environmentGrid">'+depEnvs.map(deployEnvCard).join('')+'</div>':empty('尚未登记部署环境','点击右上角“新增部署环境”，填写环境名与 Kubernetes 连接。'))+
 (releaseEnvs.length?'<div class="card"><h2>发布</h2><label for="opEnv_btn">目标环境</label>'+picker('opEnv',releaseEnvs.map((e:any)=>[e.Name,e.Name+(e.Namespace?' · '+e.Namespace+'/'+e.Workload:'')+((e.KubeContext||e.Kubeconfig)?' @'+(e.KubeContext||'current-context'):'')]))+'<div class="actions">'+button('准备发布或回退',()=>releasePreview(val('opEnv')))+'</div></div>':'')+
 (releases.length?'<h2>发布记录</h2>'+releases.map(releaseCard).join(''):'');hydratePickers(el('view'))
}
async function opsPage(){const projectPath=project?.Path;
 const history=await api().Incidents(projectPath);
 const o=await api().Observability(projectPath);const envs=(o.Environments||[]).filter((e:any)=>(e.Checks||[]).length>0);
 el('view').innerHTML=header('运维',button('观测配置',()=>observabilitySettings(o)))+
 '<p class="subtitle">Grafana / Elasticsearch / Prometheus / Loki 只读排查</p>'+
 (envs.length?'<div class="card"><h2>环境运行排查</h2><label for="opEnv_btn">目标环境</label>'+picker('opEnv',envs.map((e:any)=>[e.Name,e.Name+' · '+e.Service+' · '+((e.Checks||[]).length)+' 项检查']))+'<div class="actions">'+button('开始排查',async()=>{const v=await api().Investigate(projectPath,val('opEnv'));showIncident(v)})+'</div><small>'+envs.map((e:any)=>esc(e.Name)+(e.Deploy?'（含发布目标）':'（仅观测）')).join('　')+'</small></div>':empty('尚未配置观测环境','添加 Grafana / Elasticsearch 连接，并为环境登记检查项。',button('观测配置',()=>observabilitySettings(o),'primary')));
 hydratePickers(el('view'));el('view').insertAdjacentHTML('beforeend','<h2>排查历史</h2>'+(history.length?history.map((v:any)=>'<article class="card"><div class="row"><h3>'+esc(v.Environment)+'</h3><span class="pill">'+esc(v.Verdict)+'</span></div><p>'+esc(v.Summary)+'</p><small>'+esc(fmtTime(v.Started))+'</small><div class="actions">'+button('查看证据',()=>showIncident(v))+'</div></article>').join(''):'<p>完成一次排查后，结论和证据会保存在这里。</p>'));
}
let obsDraft:any=null,obsProjectPath="";
const obsKinds:any={grafana:'Grafana',elasticsearch:'Elasticsearch',prometheus:'Prometheus',loki:'Loki'};
const obsCheckKinds:any={metric:'指标',log:'日志',change:'变更',version:'版本'};

async function observabilitySettings(initial?:any){const projectPath=project?.Path;
 const o=initial||await api().Observability(projectPath);
 obsProjectPath=projectPath;obsDraft=JSON.parse(JSON.stringify({Connections:o.Connections||[],Environments:(o.Environments||[]).map((e:any)=>({...e,Labels:e.Labels||{},Checks:e.Checks||[],Recovery:e.Recovery||[]}))}));
 obsRender();
}
function obsRead(id:string){const n=document.getElementById(id) as HTMLInputElement|null;return n?n.value:''}
function obsChecked(id:string){const n=document.getElementById(id) as HTMLInputElement|null;return !!n?.checked}
function obsNum(id:string){const raw=obsRead(id).trim();if(!raw)return undefined;const n=Number(raw);return Number.isFinite(n)?n:undefined}
function obsInput(label:string,id:string,value:any,type='text'){return '<div><label for="'+id+'">'+esc(label)+'</label><input id="'+id+'" type="'+type+'" value="'+esc(value??'')+'" autocapitalize="off" autocorrect="off"></div>'}
function obsArea(label:string,id:string,value:any,rows=3){return '<div><label for="'+id+'">'+esc(label)+'</label><textarea id="'+id+'" rows="'+rows+'" autocapitalize="off" autocorrect="off">'+esc(value??'')+'</textarea></div>'}
function obsSelect(label:string,id:string,value:any,opts:any[],attrs=''){return '<div><label for="'+id+'_btn">'+esc(label)+'</label>'+picker(id,opts,value,attrs)+'</div>'}
function obsLabelsText(labels:any){return Object.entries(labels||{}).map(([k,v])=>k+'='+v).join('\n')}
function obsParseLabels(raw:string){const out:any={};for(const line of raw.split('\n')){const i=line.indexOf('=');if(i>0){const k=line.slice(0,i).trim(),v=line.slice(i+1).trim();if(k&&v)out[k]=v}}return out}
function obsUniqueConnID(kind:string){let id=kind,n=2;while((obsDraft.Connections||[]).some((c:any)=>c.ID===id))id=kind+'-'+n++;return id}
function obsNewConn(kind:string){const c:any={ID:obsUniqueConnID(kind),Name:obsKinds[kind],Kind:kind,URL:'',Token:''};if(kind==='grafana')c.Grafana={OrgID:1,Datasources:[{UID:'prometheus',Name:'Prometheus',Type:'prometheus'}]};if(kind==='elasticsearch')c.Elastic={Index:'logs-*',TimeField:'@timestamp',MessageFields:['message'],LevelField:'level',ServiceField:'service',EnvironmentField:'environment',Auth:'apikey'};return c}
function obsDSRow(i:number,j:number,d:any){return '<div class="obsDS"><div><label>数据源 UID</label><input id="ods'+i+'_'+j+'_UID" autocapitalize="off" autocorrect="off" value="'+esc(d.UID||'')+'"></div><div><label>名称</label><input id="ods'+i+'_'+j+'_Name" autocapitalize="off" autocorrect="off" value="'+esc(d.Name||'')+'"></div><div><label>类型</label><select id="ods'+i+'_'+j+'_Type"><option value="prometheus"'+(d.Type!=='loki'?' selected':'')+'>Prometheus</option><option value="loki"'+(d.Type==='loki'?' selected':'')+'>Loki</option></select></div><div>'+button('×',()=>{obsSync();const uid=obsDraft.Connections[i].Grafana.Datasources[j].UID;obsDraft.Connections[i].Grafana.Datasources.splice(j,1);(obsDraft.Environments||[]).forEach((e:any)=>(e.Checks||[]).forEach((c:any)=>{if(c.Datasource===uid)c.Datasource=''}));obsRender()})+'</div></div>'}
function obsConnCard(c:any,i:number){
 const kind=c.Kind||'grafana';
 const common=obsInput('连接 ID','oc'+i+'_ID',c.ID)+obsInput('名称','oc'+i+'_Name',c.Name)+obsInput('地址','oc'+i+'_URL',c.URL)+'<div>'+secret('Token','oc'+i+'_Token',c.Token||'')+'</div>';
 let body='';
 if(kind==='grafana'){
  const g=c.Grafana||{OrgID:1,Datasources:[]};
  body='<div class="obsGrid">'+common+obsInput('OrgID','oc'+i+'_OrgID',g.OrgID??1,'number')+'</div>'+
   '<label>数据源（Grafana 只代理 Prometheus / Loki）</label>'+
   (g.Datasources||[]).map((d:any,j:number)=>obsDSRow(i,j,d)).join('')+
   '<div class="actions">'+button('＋ 数据源',()=>{obsSync();const g=obsDraft.Connections[i].Grafana=obsDraft.Connections[i].Grafana||{Datasources:[]};g.Datasources=g.Datasources||[];g.Datasources.push({UID:'',Name:'',Type:'prometheus'});obsRender()})+'</div>';
 }else if(kind==='elasticsearch'){
  const e=c.Elastic||{};
  body='<div class="obsGrid">'+common+obsInput('索引模式','oc'+i+'_Index',e.Index)+obsInput('时间字段','oc'+i+'_TimeField',e.TimeField||'@timestamp')+obsInput('消息字段（逗号分隔）','oc'+i+'_MessageFields',(e.MessageFields||['message']).join(','))+obsInput('级别字段','oc'+i+'_LevelField',e.LevelField)+obsInput('服务字段','oc'+i+'_ServiceField',e.ServiceField)+obsInput('环境字段','oc'+i+'_EnvironmentField',e.EnvironmentField)+'</div>'+
   obsSelect('认证','oc'+i+'_Auth',e.Auth||'apikey',[['apikey','ApiKey'],['basic','Basic（user:pass）'],['bearer','Bearer'],['none','无认证']])+
   '<small>云托管的 ApiKey 直接填编码后的值；Basic 的密钥写成 user:pass。Token 保存在本地凭据文件 config/tokens.json。</small>';
 }else{
  body='<div class="obsGrid">'+common+'</div>';
 }
 return '<article class="card"><div class="row"><h3>'+esc(c.Name||obsKinds[kind])+' <span class="pill">'+esc(obsKinds[kind]||kind)+'</span></h3><div class="actions">'+button('测试',()=>obsTestConn(i))+button('删除',()=>{obsSync();const id=obsDraft.Connections[i].ID;obsDraft.Connections.splice(i,1);(obsDraft.Environments||[]).forEach((e:any)=>(e.Checks||[]).forEach((c:any)=>{if(c.Connection===id)c.Connection=''}));obsRender()})+'</div></div>'+body+'</article>';
}
function obsPickConn(kind:string){const allowed=kind==='log'?['grafana','elasticsearch','loki']:['grafana','prometheus'];return (obsDraft.Connections||[]).find((c:any)=>allowed.includes(c.Kind))?.ID||''}
function obsPickDS(conn:any,kind:string){const want=kind==='log'?'loki':'prometheus';const ds=conn?.Grafana?.Datasources||[];return (ds.find((d:any)=>d.Type===want)||ds[0]||{}).UID||''}
function obsUniqueCheckID(env:any){let n=1;while((env.Checks||[]).some((c:any)=>c.ID==='check-'+n))n++;return 'check-'+n}
function obsCheckCard(c:any,ei:number,ci:number){
 const p='eck'+ei+'_'+ci;
 const conns=obsDraft.Connections||[];
 const conn=conns.find((x:any)=>x.ID===c.Connection);
 const ds=conn?.Grafana?.Datasources||[];
 const allowedKinds=c.Kind==='log'?['grafana','elasticsearch','loki']:['grafana','prometheus'];
 const connOpts:any[]=[['','（未选择）']].concat(conns.filter((x:any)=>allowedKinds.includes(x.Kind)).map((x:any)=>[x.ID,x.ID+' · '+(obsKinds[x.Kind]||x.Kind)]));
 const dsOpts:any[]=[['','（自动/直连）']].concat(ds.map((d:any)=>[d.UID,d.Name||d.UID]));
 const sev:any[]=[['critical','critical'],['warn','warn'],['info','info']];
 const cmp:any[]=[['baseline','对比基线'],['none','不比较']];
 let body='';
 if(c.Kind!=='change'){
  body+='<div class="obsGrid">'+obsSelect('连接',p+'_Connection',c.Connection,connOpts,'data-obs-conn="1"')+obsSelect('严重级别',p+'_Severity',c.Severity||'warn',sev)+obsSelect('比较',p+'_Compare',c.Compare||'baseline',cmp)+'</div>';
  if(conn?.Kind==='grafana')body+=obsSelect('数据源',p+'_Datasource',c.Datasource||'',dsOpts);
  body+=obsArea('查询（PromQL / LogQL / ES DSL）',p+'_Query',c.Query||'',4);
 }
 if(c.Kind==='metric'){
  body+='<div class="obsGrid">'+obsInput('最小值',p+'_Min',c.Min??'','number')+obsInput('最大值',p+'_Max',c.Max??'','number')+obsInput('单位',p+'_Unit',c.Unit||'')+obsSelect('聚合',p+'_Reduce',c.Reduce||'',[['','单样本'],['sum','sum'],['avg','avg'],['max','max'],['min','min'],['last','last']])+'</div>';
 }
 return '<div class="obsCheck"><div class="row"><h4>'+esc(c.Title||obsCheckKinds[c.Kind]||c.Kind)+' <span class="obsBadge">'+esc(obsCheckKinds[c.Kind]||c.Kind)+'</span></h4><div class="actions">'+button('删除',()=>{obsSync();obsDraft.Environments[ei].Checks.splice(ci,1);obsRender()})+'</div></div>'+
  '<div class="obsGrid">'+obsInput('检查 ID',p+'_ID',c.ID)+obsInput('标题',p+'_Title',c.Title||'')+'</div>'+body+'</div>';
}
function obsEnvCard(e:any,i:number){
 const checks=(e.Checks||[]).map((c:any,j:number)=>obsCheckCard(c,i,j)).join('');
 return '<article class="card"><div class="row"><h3>'+esc(e.Name||'新环境')+'</h3><div class="actions">'+button('＋ 指标',()=>obsAddCheck(i,'metric'))+button('＋ 日志',()=>obsAddCheck(i,'log'))+button('＋ 变更',()=>obsAddCheck(i,'change'))+button('＋ 版本',()=>obsAddCheck(i,'version'))+button('删除环境',()=>{obsSync();obsDraft.Environments.splice(i,1);obsRender()})+'</div></div>'+
  '<div class="obsGrid">'+obsInput('环境名称','oe'+i+'_Name',e.Name)+obsInput('服务名','oe'+i+'_Service',e.Service)+obsInput('窗口（分钟）','oe'+i+'_WindowMinutes',e.WindowMinutes||10,'number')+'</div>'+
  obsArea('标签（每行 key=value）','oe'+i+'_Labels',obsLabelsText(e.Labels),2)+
  '<div class="row"><label class="tick"><input id="oe'+i+'_AllowAgent" type="checkbox" '+(e.AllowAgent?'checked':'')+'>允许 Agent 查询</label><label class="tick"><input id="oe'+i+'_AllowAdhoc" type="checkbox" '+(e.AllowAdhoc?'checked':'')+'>允许自由查询</label></div>'+
  '<label>检查项</label>'+(checks||'<p>尚未添加检查项。</p>')+'</article>';
}
function obsAddConn(kind:string){obsSync();obsDraft.Connections.push(obsNewConn(kind));obsRender()}
function obsAddEnv(){obsSync();let n=(obsDraft.Environments||[]).length+1,name='env-'+n;while((obsDraft.Environments||[]).some((e:any)=>e.Name===name))name='env-'+(++n);obsDraft.Environments.push({Name:name,Service:'',WindowMinutes:10,Labels:{},Checks:[],Recovery:[],AllowAgent:false,AllowAdhoc:false});obsRender()}
function obsAddCheck(ei:number,kind:string){obsSync();const env=obsDraft.Environments[ei];const c:any={ID:obsUniqueCheckID(env),Title:obsCheckKinds[kind],Kind:kind,Severity:kind==='version'?'critical':kind==='log'||kind==='change'?'info':'warn',Compare:kind==='change'?'none':'baseline'};if(kind!=='change'){c.Connection=obsPickConn(kind);const conn=(obsDraft.Connections||[]).find((x:any)=>x.ID===c.Connection);if(conn?.Kind==='grafana')c.Datasource=obsPickDS(conn,kind);if(kind==='metric'){c.Unit='';c.Reduce=''}}env.Checks.push(c);obsRender()}
function obsSync(){
 if(!obsDraft)return;
 const idMap:any={};
 (obsDraft.Connections||[]).forEach((c:any,i:number)=>{
  const oldID=c.ID;c.ID=obsRead('oc'+i+'_ID');if(oldID&&c.ID&&oldID!==c.ID)idMap[oldID]=c.ID;
  c.Name=obsRead('oc'+i+'_Name');c.URL=obsRead('oc'+i+'_URL');c.Token=obsRead('oc'+i+'_Token');
  if(c.Kind==='grafana'){c.Grafana=c.Grafana||{Datasources:[]};c.Grafana.OrgID=Number(obsRead('oc'+i+'_OrgID'))||0;(c.Grafana.Datasources||[]).forEach((d:any,j:number)=>{d.UID=obsRead('ods'+i+'_'+j+'_UID');d.Name=obsRead('ods'+i+'_'+j+'_Name');d.Type=obsRead('ods'+i+'_'+j+'_Type')})}
  if(c.Kind==='elasticsearch'){c.Elastic=c.Elastic||{};c.Elastic.Index=obsRead('oc'+i+'_Index');c.Elastic.TimeField=obsRead('oc'+i+'_TimeField');c.Elastic.MessageFields=obsRead('oc'+i+'_MessageFields').split(',').map((v:string)=>v.trim()).filter(Boolean);c.Elastic.LevelField=obsRead('oc'+i+'_LevelField');c.Elastic.ServiceField=obsRead('oc'+i+'_ServiceField');c.Elastic.EnvironmentField=obsRead('oc'+i+'_EnvironmentField');c.Elastic.Auth=obsRead('oc'+i+'_Auth')}
 });
 (obsDraft.Environments||[]).forEach((e:any,i:number)=>{
  e.Name=obsRead('oe'+i+'_Name');e.Service=obsRead('oe'+i+'_Service');e.WindowMinutes=Number(obsRead('oe'+i+'_WindowMinutes'))||0;e.Labels=obsParseLabels(obsRead('oe'+i+'_Labels'));e.AllowAgent=obsChecked('oe'+i+'_AllowAgent');e.AllowAdhoc=obsChecked('oe'+i+'_AllowAdhoc');
  (e.Checks||[]).forEach((c:any,j:number)=>{
   const p='eck'+i+'_'+j;c.ID=obsRead(p+'_ID');c.Title=obsRead(p+'_Title');
   if(c.Kind!=='change'){c.Connection=obsRead(p+'_Connection');c.Severity=obsRead(p+'_Severity');c.Compare=obsRead(p+'_Compare');c.Query=obsRead(p+'_Query');if(document.getElementById(p+'_Datasource'))c.Datasource=obsRead(p+'_Datasource')}
   if(c.Kind==='metric'){c.Min=obsNum(p+'_Min');c.Max=obsNum(p+'_Max');c.Unit=obsRead(p+'_Unit');c.Reduce=obsRead(p+'_Reduce')}else{delete c.Min;delete c.Max;delete c.Unit;delete c.Reduce}
  });
  e.Recovery=(e.Recovery||[]).filter((id:string)=>(e.Checks||[]).some((c:any)=>c.ID===id));
 });
 (obsDraft.Environments||[]).forEach((e:any)=>(e.Checks||[]).forEach((c:any)=>{if(idMap[c.Connection])c.Connection=idMap[c.Connection]}));
}
async function obsTestConn(i:number){
 obsSync();
 try{await api().TestConnectionConfig(obsDraft.Connections[i]);el('obsTestResult').innerHTML=pre('连接正常')}catch(e){if(e instanceof StaleViewError)return;el('obsTestResult').innerHTML='<p class="danger">'+esc(String(e))+'</p>'}
}
async function obsSave(){
 obsSync();
 const envs=JSON.parse(JSON.stringify(obsDraft.Environments));
 const conns=JSON.parse(JSON.stringify(obsDraft.Connections));
 await api().SaveObservability(obsProjectPath,{Connections:conns,Environments:envs});
 await done();
}
function obsRender(){
 if(!obsDraft)return;
 actions.clear();
 const conns=(obsDraft.Connections||[]).map((c:any,i:number)=>obsConnCard(c,i)).join('');
 const envs=(obsDraft.Environments||[]).map((e:any,i:number)=>obsEnvCard(e,i)).join('');
 modal('观测配置',
  '<div class="row"><h2>观测连接</h2><div class="actions">'+button('＋ Grafana',()=>obsAddConn('grafana'))+button('＋ Elasticsearch',()=>obsAddConn('elasticsearch'))+button('＋ Prometheus',()=>obsAddConn('prometheus'))+button('＋ Loki',()=>obsAddConn('loki'))+'</div></div>'+
  (conns||'<p>还没有观测连接。</p>')+
  '<h2>环境与检查项</h2><div class="actions">'+button('＋ 环境',obsAddEnv)+'</div>'+
  (envs||'<p>还没有环境。</p>')+
  '<div id="obsTestResult"></div>'+
  '<div class="actions">'+button('保存观测配置',obsSave,'primary')+button('关闭',()=>done())+'</div>');
 dialog().classList.add('wide');
 document.querySelectorAll<HTMLInputElement>('input[data-obs-conn]').forEach(sel=>{sel.onchange=()=>{obsSync();obsRender()}});
}
function showIncident(v:any){
 const label:any={healthy:'健康',degraded:'异常',unknown:'证据不足',recovered:'已恢复'};
 const findings=(v.Findings||[]).map((f:any)=>'<div class="card"><div class="row"><h3>'+esc(f.Title)+'</h3><span class="pill">'+esc(f.Severity)+' · '+esc(f.Status)+'</span></div><p>'+esc(f.Reason||'')+'</p><small>当前 '+esc(f.Value||'-')+(f.Baseline?' · 基线 '+esc(f.Baseline):'')+'</small></div>').join('');
 const evidence=(v.Evidence||[]).map((e:any)=>{
  const sig=(e.Signatures||[]).map((s:any)=>s.Count+'× '+s.Pattern+'\n  例 '+s.Sample).join('\n');
  const text=['状态 '+e.Status+'　样本 '+e.Samples+'　值 '+e.Value,e.From+' → '+e.To,'查询 '+e.Query,e.Preview?'样例:\n'+e.Preview:'',sig?'日志签名:\n'+sig:'',(e.Issues||[]).join('\n')].filter(Boolean).join('\n');
  return '<details><summary>'+esc(e.Kind)+' · '+esc(e.Title)+' · '+esc(e.Status)+'</summary>'+pre(text)+'</details>';
 }).join('');
 const timeline=(v.Timeline||[]).map((c:any)=>c.At+'　'+c.Kind+'　'+c.Title).join('\n');
 const prompt='排查 '+v.Environment+' 的运行异常（结论 '+v.Verdict+'）。发现：'+((v.Findings||[]).map((f:any)=>f.Title).join('；')||'无')+'。证据记录 '+v.ID+'。请先复核证据，再定位代码或给出处置建议。';
 modal('排查 · '+v.Environment,
  '<div class="row"><h2>'+esc(label[v.Verdict]||v.Verdict)+'</h2><span class="pill">'+esc(v.WindowMinutes)+' 分钟窗口</span></div><p>'+esc(v.Summary)+'</p>'+
  '<h3>发现</h3>'+(findings||'<p>无</p>')+
  '<h3>证据</h3>'+(evidence||'<p>无</p>')+
  '<h3>变更时间线</h3>'+pre(timeline||'无')+
  '<h3>下一步</h3>'+pre((v.NextChecks||[]).join('\n')||'无')+
  '<div class="actions">'+button('转为修复任务',async()=>{await startTask(prompt,v.ID)})+'</div>');
}
async function releasePreview(env:string){const projectPath=project?.Path;
 const p=await api().Platform(projectPath),releases=await api().Releases(projectPath),target=(p.Environments||[]).find((e:any)=>e.Name===env);
 const images=[...new Set<string>([...(target?.Images||[]),...releases.filter((r:any)=>r.Environment===env).flatMap((r:any)=>[r.Image,r.PreviousImage]).filter(Boolean)])];
 modal('部署 · '+env,'<p>使用此环境保存的 Kubernetes 连接和 YAML，选择本次镜像后预览部署。</p><label for="kind_btn">操作</label>'+picker('kind',[['发布','发布'],['回退','回退']],'发布')+field('目标镜像（新镜像含 @sha256:…；留空沿用 YAML，回退自动选择）','image','')+'<datalist id="imageOptions">'+images.map(x=>'<option value="'+esc(x)+'">').join('')+'</datalist><details><summary>来源追溯（可选）</summary>'+field('来源 CI 运行','source')+'</details><div class="actions">'+button('预览部署',async()=>releaseApproval(await api().PrepareRelease(projectPath,env,val('kind'),val('source'),val('image'))),'primary')+'</div>');el('image').setAttribute('list','imageOptions');
}

function releaseApproval(r:any){
 const lines=[
  '环境     '+r.Environment,
  '工作负载 '+r.Namespace+'/'+r.Workload+' · '+r.Container,
  '方式     '+r.Mode,
  (r.Cluster||r.KubeContext)?'集群     '+(r.Cluster||'')+(r.KubeContext?' · '+r.KubeContext:''):'',
  '当前     '+(r.PreviousImage||r.Previous||'未知'),
  '目标     '+(r.Image||r.Digest),
  r.ManifestCommit?'清单提交 '+r.ManifestCommit:'',
  r.SourceSHA?'来源提交 '+r.SourceSHA:'',
  '有效至   '+fmtTime(r.Expires)
 ].filter(Boolean);
 modal('审批 · '+r.Kind,pre(lines.join('\n'))+button('确认执行'+r.Kind,async()=>{await api().ApproveRelease(r.ID);await done()},'primary'))
}
async function start(){dialog().addEventListener('cancel',()=>{dialogEpoch++});await resolveRepos();await render();window.runtime?.EventsOn('task:changed',()=>{if(page!=='tasks'||dialog().open)return;clearTimeout(refreshTimer);refreshTimer=setTimeout(()=>refreshMsgs().catch(report),120)})}
start().catch(report)
