import {headerEditor,initialHeaders} from './http_headers';
import {editPipeline,pipelineTarget,type Pipeline} from './pipeline';
import {icon,projectNav,initAppearance} from './appearance';
import {openInvestigation,discoverySummary} from './smart_observation';
import {modelSettings} from './model_settings';
import {deploymentTargets,evidenceText,type BuildDraft,type BuildSource} from "./delivery";
import {el,esc,val,checked,field,area,check,secret,picker,closePickers,hydratePickers,pre,fmtTime,header,empty} from "./ui";
import {runKey,runState,queued,running,stateText,historyTable,historyRow,runRow} from "./history";
import {firstLine,firstUser,when,clock,statusLabel,statusClass,md,stepsHtml} from "./chat_render";
import {scopedClient, StaleViewError} from "./view_scope";
declare global { interface Window { go:any;runtime:any } }
export {};
initAppearance();
let viewEpoch=0,dialogEpoch=0;
const viewIdentity=()=>[viewEpoch,project?.Path||'',page,activeChat,newChat,showChats].join('|');
const api=()=>scopedClient(window.go.main.App,()=>viewIdentity()+'|'+dialogEpoch+'|'+dialog().open);
const isJenkinsCI=(ci:any)=>String(ci?.Provider||'').toLowerCase()==='jenkins'||(!ci?.Provider&&!!(ci?.URL||ci?.Job));
const dialog=()=>el<HTMLDialogElement>('dialog');
type Repo={path:string;project?:any;error?:string};
let sending=false;
const modelDrafts=new Map<string,string>();
let pendingRefresh=false,pollTimer:any;
const chatDrafts=new Map<string,string>();
let project:any=null,page='tasks',skills:any[]=[],servers:any[]=[],tasks:any[]=[],bindings:any[]=[],grants:any[]=[];
let activeChat='',newChat=false,showChats=false,refreshTimer:any;
let taskOffset=0,taskHasMore=false,archivedChats=false,currentTask:any=null,refreshSequence=0;
const buildDrafts=new Map<string,BuildDraft>();
const incidentDrafts=new Map<string,string>();
let repos:Repo[]=[],active='',expanded=new Set<string>();
let actions=new Map<string,()=>unknown>(),serial=0;
function button(label:string,fn:()=>unknown,cls='',id='',symbol?:Parameters<typeof icon>[0]){const k=String(++serial);const stamp=viewIdentity();actions.set(k,()=>{if(viewIdentity()!==stamp)return;return fn()});return `<button class="${cls}" data-act="${k}"${id?' id="'+id+'"':''}>${symbol?icon(symbol):''}${esc(label)}</button>`}
async function toggleFullscreen(){
 const rt=(window as any).runtime;
 try{
  if(rt?.WindowFullscreen){if(rt.WindowIsFullscreen&&await rt.WindowIsFullscreen())rt.WindowUnfullscreen?.();else rt.WindowFullscreen?.();return}
  if(document.fullscreenElement)await document.exitFullscreen();else await document.documentElement.requestFullscreen();
 }catch(e){report('当前窗口不支持全屏')}
}
type NoticeTone='success'|'error'|'info'|'warn';
let noticeTimer:ReturnType<typeof setTimeout>;
function dismissNotice(){
 clearTimeout(noticeTimer);el('notice').hidden=true
}
function notifyUser(message:string,tone:NoticeTone='info'){
 const node=el('notice');
 clearTimeout(noticeTimer);
 node.dataset.tone=tone;node.textContent=message;node.hidden=false;
 if(tone==='success'||tone==='info')noticeTimer=setTimeout(dismissNotice,4000)
}
function report(e:unknown){
 if(e instanceof StaleViewError)return;
 if(!dialog().open){notifyUser(String(e),'error');return}
 const box=el('dialogError');
 box.textContent=String(e);box.hidden=false;box.scrollIntoView({block:'nearest'})
}
let draftVersion=0;
function invalidateProbe(){
 draftVersion++;
 const result=el('probeResult');
 if(result)result.hidden=true
}
function probeButton(test:()=>Promise<string>,label='测试连接'){
 return button(label,async()=>{
  const version=++draftVersion,result=el('probeResult');
  result.hidden=false;result.dataset.tone='info';result.textContent='正在只读检查…';
  try{
   const message=await test();
   if(version!==draftVersion)return;
   result.dataset.tone='success';result.textContent=message
  }catch(e){
   if(e instanceof StaleViewError||version!==draftVersion)return;
   result.dataset.tone='error';result.textContent=String(e)
  }
 })
}
const probeResult='<p id="probeResult" role="status" hidden></p>';
function modal(title:string,html:string){draftVersion++;dialogEpoch++;const d=dialog();d.classList.remove('wide');el('dialogBody').innerHTML='<h2>'+esc(title)+'</h2><p id="dialogError" role="alert" hidden></p>'+html;hydratePickers(el('dialogBody'));if(!d.open)d.showModal()}
let imeComposing=false,lastCompositionAt=0;
const markComposing=()=>{imeComposing=true;lastCompositionAt=Date.now()};
document.addEventListener('input',ev=>{
 if((ev.target as Element).closest('#dialogBody'))invalidateProbe()
});
document.addEventListener('compositionstart',markComposing,true);
document.addEventListener('compositionupdate',markComposing,true);
document.addEventListener('compositionend',()=>{imeComposing=false;lastCompositionAt=Date.now()},true);
document.addEventListener('keydown',ev=>{const t=ev.target as HTMLElement;if(t?.id!=='goal'||ev.key!=='Enter'||ev.shiftKey||ev.isComposing||ev.keyCode===229)return;if(imeComposing&&Date.now()-lastCompositionAt<1500)return;ev.preventDefault();sendTask().catch(report)});
document.addEventListener('keydown',ev=>{if(ev.key==='F11'||(ev.metaKey&&ev.ctrlKey&&ev.key.toLowerCase()==='f')){ev.preventDefault();if(!imeComposing)toggleFullscreen().catch(report)}});
document.addEventListener('click',async ev=>{if((ev.target as Element).id==='dismissNotice'){dismissNotice();return}closePickers(ev.target as Element);const reveal=(ev.target as Element).closest<HTMLButtonElement>('button[data-reveal]');if(reveal){const input=el<HTMLInputElement>(reveal.dataset.reveal!);const show=input.type==='password';input.type=show?'text':'password';reveal.textContent=show?'隐藏':'显示';return}const b=(ev.target as Element).closest<HTMLButtonElement>('button[data-act],button[data-page],button[data-proj],button[data-remove],button[data-chat],button[data-toggle],#addProject');if(!b)return;
 try{if(b.dataset.page||b.dataset.proj!==undefined)dismissNotice();if(dialog().open&&el('dialogError'))el('dialogError').hidden=true;b.disabled=true;if(b.dataset.remove!==undefined)await removeProject(Number(b.dataset.remove));else if(b.dataset.toggle!==undefined)toggleProject(Number(b.dataset.toggle));else if(b.dataset.chat!==undefined){activeChat=b.dataset.chat;newChat=false;showChats=false;await render()}else if(b.id==='addProject')await pick();else if(b.dataset.page!==undefined&&b.dataset.proj!==undefined)await openPage(Number(b.dataset.proj),b.dataset.page);else if(b.dataset.proj!==undefined)await openProject(Number(b.dataset.proj));else if(b.dataset.page){page=b.dataset.page;await render()}else await actions.get(b.dataset.act!)?.()}catch(e){report(e)}finally{b.disabled=false}});
function storedRepos():string[]{const raw=localStorage.getItem('projects');if(raw){try{const v=JSON.parse(raw);if(Array.isArray(v))return v.filter(x=>typeof x==='string')}catch{}}const legacy=localStorage.getItem('project');return legacy?[legacy]:[]}
function saveRepos(){localStorage.setItem('projects',JSON.stringify(repos.map(r=>r.path)));if(active)localStorage.setItem('activeProject',active);else localStorage.removeItem('activeProject')}
function storedExpanded():string[]{const raw=localStorage.getItem('expandedProjects');if(!raw)return [];try{const v=JSON.parse(raw);return Array.isArray(v)?v.filter(x=>typeof x==='string'):[]}catch{return []}}
function saveExpanded(){localStorage.setItem('expandedProjects',JSON.stringify([...expanded]))}
function toggleProject(i:number){const r=repos[i];if(!r)return;if(expanded.has(r.path))expanded.delete(r.path);else expanded.add(r.path);saveExpanded();render().catch(report)}
async function resolveRepos(){repos=storedRepos().map(path=>({path}));await Promise.all(repos.map(async r=>{try{r.project=await api().Project(r.path)}catch(e){if(e instanceof StaleViewError)return;r.error=String(e)}}));const saved=localStorage.getItem('activeProject')||'';active=(repos.find(r=>r.path===saved&&r.project)||repos.find(r=>r.project))?.path||'';project=repos.find(r=>r.path===active)?.project||null;const savedExpanded=localStorage.getItem('expandedProjects');expanded=new Set(storedExpanded().filter(p=>repos.some(r=>r.path===p)));if(savedExpanded===null&&active)expanded.add(active);saveRepos();saveExpanded()}
function renderRepos(){
 el('projectList').innerHTML=repos.map((r,i)=>{
  const on=r.path===active,open=expanded.has(r.path);
  const nav=projectNav(i);
  return '<div class="repo'+(on?' active':'')+(open?' open':'')+'"><div class="repoHead"><button class="caret" data-toggle="'+i+'" aria-expanded="'+open+'" aria-label="'+(open?'收起':'展开')+'" title="'+(open?'收起':'展开')+'">'+(open?'▾':'▸')+'</button><button class="project" data-proj="'+i+'" title="'+esc(r.path)+'">'+(r.project?icon('folder')+esc(r.path.split('/').pop()):'⚠　'+esc(r.path.split('/').pop()))+'</button><button class="remove" data-remove="'+i+'" title="从列表移除" aria-label="从列表移除">×</button></div>'+(open?nav:'')+'</div>'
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
async function done(message=''){dialogEpoch++;dialog().close();if(message)notifyUser(message,'success');await render()}
async function render(){resetHistory();clearTimeout(pollTimer);viewEpoch++;if(!dialog().open)actions.clear();const view=el('view');view.innerHTML='<p>正在读取…</p>';
 renderRepos();document.querySelectorAll('[data-page]').forEach(n=>{const node=n as HTMLElement;const owner=node.dataset.proj;const ownerActive=owner===undefined||repos[Number(owner)]?.path===active;node.classList.toggle('active',node.dataset.page===page&&ownerActive)});
 const needsProject:Record<string,string>={tasks:'任务工作台',build:'构建',deploy:'部署',pipeline:'流水线',ops:'运维'};
 if(!project&&needsProject[page]){const hint=page==='tasks'?'选择项目后，可与 Agent 连续对话并直接修改本地文件。':'选择项目后可使用构建、部署和运维功能。';view.innerHTML=header(needsProject[page])+empty('尚未选择项目目录',hint,button('添加项目',pick,'primary'));return}
 if(page==='tasks'){await tasksPage();return}
 if(page==='build'){await buildPage();return}if(page==='deploy'){await deployPage();return}if(page==='pipeline'){await pipelinePage();return}if(page==='ops'){await opsPage();return}if(page==='settings'){await settings();return}if(page==='skills'){await skillPage();return}if(page==='servers'){await serverPage();return}
}
const {settings,editModel}=modelSettings({api,button,modal,confirmAction,report,notifyUser,render,done});
function changeButtons(t:any,turn:number,paths:string[],undone:string[]=[]){
 if(!paths?.length)return '';
 return '<div class="changed" id="changes-'+turn+'"><span class="changedLabel">改动 '+paths.length+' 个文件</span>'+
  paths.map(path=>button((undone?.includes(path)?'已撤销 · ':'')+path,()=>showFileDiff(t,turn,path,paths,undone),'fileChip')).join('')+
  (!t.ArchivedAt&&paths.some(p=>!undone?.includes(p))?button('撤销本轮',()=>confirmUndo(t,turn,'',paths,undone),'quiet danger'):'')+'</div>'
}
async function showFileDiff(t:any,turn:number,path:string,paths:string[],undone:string[]){
 const diff=await api().FileDiff(t.Project,t.ID,turn,path);
 const lines=diff.Patch.split('\n').map((line:string,i:number)=>{
  const kind=line.startsWith('@@')?'hunk':i<2?'':line.startsWith('+')?'added':line.startsWith('-')?'removed':'';
  return '<span class="'+kind+'">'+esc(line)+'</span>'
 }).join('');
 const reason=diff.Undone?'已撤销此文件的改动':diff.Blocked;
 modal(diff.Kind+' · '+path,'<pre class="filePatch">'+lines+'</pre>'+
  (reason?'<p>'+esc(reason)+'</p>':t.ArchivedAt?'':button('撤销此文件',()=>confirmUndo(t,turn,path,paths,undone),'danger')));
 dialog().classList.add('wide')
}
function confirmUndo(t:any,turn:number,path:string,paths:string[],undone:string[]){
 const targets=path?[path]:paths.filter(p=>!undone?.includes(p));
 modal(path?'撤销此文件':'撤销本轮改动',
  '<p>以下文件将恢复到本轮开始前的状态，本轮新建的文件将被删除。如果检测到后续改动，将停止撤销。不会撤销外部工具操作。</p>'+
  pre(targets.join('\n'))+'<div class="actions">'+button('取消',()=>dialog().close())+
  button('确认撤销',async()=>{
   await api().UndoFiles(t.Project,t.ID,turn,path);
   dialogEpoch++;dialog().close();
   const row=el('changes-'+turn);
   if(row)row.outerHTML=changeButtons(t,turn,paths,[...new Set([...(undone||[]),...targets])]);
   notifyUser('文件改动已撤销','success');
   await refreshMsgs()
  },'danger')+'</div>')
}
function messageHtml(m:any,latest=false,task:any=null,index=0){
 const agent=m.Role!=='user';
 const files=agent&&m.Files?.length?(m.Recorded?changeButtons(task,index,m.Files,m.Undone):
  '<div class="changed">'+m.Files.map((path:string)=>'<span class="fileChip">'+esc(path)+'</span>').join('')+'<small>旧记录没有快照，无法查看差异或撤销</small></div>'):'';
 if(agent)return '<div class="msgRow agent"><span class="avatar" aria-hidden="true">'+icon('terminal')+'</span><div class="agentBody"><div class="msgHead"><b>Agent</b>'+(m.Regenerated?'<small>重新生成</small>':'')+'<small>'+esc(clock(m.At))+'</small></div>'+(m.StepsCount?button('查看执行过程 · '+m.StepsCount+' 步',()=>showMessageSteps(task.Project,task.ID,index)):stepsHtml(m.Steps,latest))+'<div class="md">'+md(m.Text)+'</div>'+files+'</div></div>';
 return '<div class="msgRow user"><div class="msg user"><p>'+esc(m.Text)+'</p>'+files+'<div class="msgFoot"><small>'+esc(clock(m.At))+'</small></div></div></div>';
}
function chatEmpty(){return '<div class="chatEmpty"><div class="emptyIcon">'+icon('terminal')+'</div><h2>开始新对话</h2><p class="mono">'+icon('folder')+esc(project.Path)+'</p></div>'}
function liveStepsHtml(steps:any[],running:boolean){const label=running?'正在执行':'执行已停止';return '<div class="msgRow agent"><span class="avatar" aria-hidden="true">'+icon('terminal')+'</span><div class="agentBody liveSteps"><div class="msgHead"><b>Agent</b><small>'+label+'</small></div>'+stepsHtml(steps,true,true,true)+(running?'<div class="liveHint"><span class="dots"><i></i><i></i><i></i></span>正在处理…</div>':'')+'</div></div>'}
function messageRows(t:any){
 return (t.Messages||[]).map((m:any,i:number)=>messageHtml(m,false,t,(t.MessageOffset||0)+i)).join('')
}
function threadMessages(t:any){
 const older=t.MessageOffset?'<div id="older" data-before="'+t.MessageOffset+'">'+button('加载更早消息',loadOlder)+'</div>':'';
 return older+messageRows(t)+'<div id="liveTail">'+liveTail(t)+'</div>'
}
async function loadOlder(){
 const box=el('chatThread'),marker=el('older');
 if(!marker?.dataset.before||marker.dataset.busy)return;
 marker.dataset.busy='1';
 try{
  const older=await api().TaskMessages(currentTask.Project,currentTask.ID,Number(marker.dataset.before));
  const height=box.scrollHeight,top=box.scrollTop;
  marker.insertAdjacentHTML('afterend',messageRows(older));
  marker.dataset.before=String(older.MessageOffset||0);
  if(!older.MessageOffset)marker.remove();
  box.scrollTop=top+box.scrollHeight-height
 }finally{delete marker.dataset.busy}
}
function liveTail(t:any){const parts:string[]=[];
 if(t.Status!=='运行中'&&t.PendingFiles?.length)parts.push(changeButtons(t,(t.MessageOffset||0)+(t.Messages||[]).length,t.PendingFiles,t.PendingUndone));const live=t.LiveSteps||[];if(live.length)parts.push(liveStepsHtml(live,t.Status==='运行中'));if(t.Status==='运行中'&&!live.length)parts.push('<div class="msgRow agent"><span class="avatar" aria-hidden="true">'+icon('terminal')+'</span><div class="typingLine"><span class="dots"><i></i><i></i><i></i></span><small>正在处理…</small></div></div>');return parts.join('')}
function contextUsage(h:any){
 return h?.Limit?Math.min(100,Math.ceil(h.Used*100/h.Limit))+'%':''
}
async function showContext(t:any,compact=false){
 const h=await api().ChatContext(t.Project,t.ID,compact);
 const canCompact=!t.ArchivedAt&&t.Status!=='运行中'&&h.Through<h.Total;
 modal('会话上下文','<div class="row"><b>历史文本占用 '+contextUsage(h)+'</b><small>'+h.Used.toLocaleString()+' / '+h.Limit.toLocaleString()+' 字节</small></div>'+
  '<progress class="contextMeter" value="'+h.Used+'" max="'+h.Limit+'"></progress>'+
  '<p>已完成 '+h.Total+' 条消息，'+h.Through+' 条已纳入摘要。只统计历史文本，不含系统提示、当前请求和工具输出。</p>'+
  (h.Summary?'<h3>本地摘要</h3>'+pre(h.Summary):'')+
  '<p>压缩会提取较早的目标、文件和结论，可能省略细节。原始消息仍可查看，无需调用模型。</p>'+
  (canCompact?button('压缩上下文',()=>showContext(t,true),'primary'):'')+
  (compact?'<p role="status">已更新上下文，下一轮对话生效。</p>':''))
}
function threadStatus(t:any){
 const running=t.Status==='运行中',msgs=t.Messages||[],last=msgs[msgs.length-1];
 const controls=[button(('上下文 '+contextUsage(t.History)).trim(),()=>showContext(t),'quiet')];
 if(t.BuildSource){
  const source:BuildSource=t.BuildSource;
  controls.push(button('来源构建',()=>inspectBuild(source.URL)));
  if(!running&&!t.ArchivedAt)controls.push(button('重新构建',()=>rebuild(source)))
 }
 if(running)controls.push(button('取消',async()=>{await api().Cancel(t.ID);await refreshMsgs()}));
 else if(!t.ArchivedAt&&last?.Role==='user')controls.push(button('继续',async()=>{await api().ResumeWithModel(t.ID,selectedModel());await refreshMsgs()}));
 else if(!t.ArchivedAt&&last?.Role==='assistant')controls.push(button('重新生成',async()=>{
  await api().Regenerate(t.Project,t.ID,selectedModel(),(t.MessageOffset||0)+msgs.length);
  await refreshMsgs();scrollThread()
 },'quiet'));
 return '<div class="runState"><span class="dot '+statusClass(t.Status)+'"></span><span class="runLabel">'+esc(statusLabel(t.Status))+'</span>'+(t.Skill?'<span class="pill">Skill · '+esc(t.Skill)+'</span>':'')+'</div><div class="actions">'+controls.join('')+'</div>'+(t.Problem?'<p class="danger">'+esc(t.Problem)+'</p>':'')
}
let chatModels:any[]=[],chatModelID='';
function selectedModel(){
 const id=el<HTMLInputElement>('chatModel')?.value||chatModelID;
 if(!id)throw '请先选择可用模型';
 return id
}
function modelOptions(){
 const counts=new Map<string,number>();
 return chatModels.map(m=>{
  if(!chatModels.some(other=>other.ID!==m.ID&&other.Model===m.Model))return [m.ID,m.Model];
  const label=m.Model+' · '+(m.ProviderName||m.Endpoint),n=(counts.get(label)||0)+1;
  counts.set(label,n);
  return [m.ID,label+(n>1?' ('+n+')':'')]
 })
}
function composer(running=false,fresh=false){
 const model=chatModels.length?picker('chatModel',modelOptions(),chatModelID):button('添加提供商',()=>editModel(null));
 const path=project.Path,draft=fresh?buildDrafts.get(path):undefined;
 const attachment=draft?'<div class="actions">'+button('核对构建证据',()=>reviewEvidence(draft))+button('移除关联',()=>{buildDrafts.delete(path);return render()})+'<small>证据随消息发送给模型</small></div>':'';
 return '<div class="composer"><div class="composerBox">'+attachment+'<textarea id="goal" aria-label="对话输入" rows="2" autocomplete="off" autocorrect="off" autocapitalize="off" spellcheck="false" placeholder="'+(running?'等待本轮完成…':fresh?'描述任务或输入问题…':'继续对话…')+'"></textarea><div class="composerBar">'+model+'<span class="keyHint">Shift + Enter 换行</span>'+button('发送',sendTask,'primary send','sendBtn','send')+'</div></div></div>'
}
function chatHeader(){
 return header('任务工作台',button('新对话',()=>{newChat=true;activeChat='';showChats=false;archivedChats=false;taskOffset=0;return render()},'primary','','plus')+button('会话历史',()=>{showChats=true;newChat=false;archivedChats=false;taskOffset=0;return render()},'','','history'))
}
function chatItem(t:any){const first=firstUser(t)||'未命名会话';const preview=t.Status==='运行中'?'Agent 正在处理…':t.Problem||t.Preview||'等待回复';return '<button class="chatItem" data-chat="'+t.ID+'"><span class="chatMain"><span class="chatHead"><b>'+esc(firstLine(first,64))+'</b><span class="pill '+statusClass(t.Status)+'">'+esc(statusLabel(t.Status))+'</span></span><span class="chatPreview">'+esc(firstLine(preview,110))+'</span><span class="chatMeta">'+esc(when(t.Updated))+' · '+t.MessageCount+' 条消息</span></span><span class="chatChevron">›</span></button>'}
function taskListControls(){return '<div class="actions">'+button(archivedChats?'查看活跃会话':'查看归档',()=>{archivedChats=!archivedChats;taskOffset=0;activeChat='';showChats=true;newChat=false;return render()})+(taskOffset?button('上一页',()=>{taskOffset=Math.max(0,taskOffset-30);return render()}):'')+(taskHasMore?button('下一页',()=>{taskOffset+=30;return render()}):'')+'</div>'+(archivedChats?'<small>归档超过 30 天的会话会在应用启动时清理，待恢复会话除外。</small>':'')}
function taskActions(t:any){const path=t.Project,id=t.ID;return button(t.ArchivedAt?'恢复会话':'归档',async()=>{await api().ArchiveTask(path,id,!t.ArchivedAt);activeChat='';showChats=true;await render()})+button('删除会话',()=>confirmAction('删除会话','永久删除该会话及执行记录，不会删除项目文件。',async()=>{await api().DeleteTask(path,id);activeChat='';showChats=true}))}
async function showMessageSteps(path:string,id:string,index:number){const steps=await api().MessageSteps(path,id,index);modal('执行过程',stepsHtml(steps,true,true))}

function bindComposer(){const g=el<HTMLTextAreaElement>('goal');if(!g)return;const draftKey=project.Path+'|'+(activeChat||'new');g.value=chatDrafts.get(draftKey)||'';let composing=false;const fit=()=>{g.style.height='auto';g.style.height=Math.min(g.scrollHeight,180)+'px'};g.addEventListener('compositionstart',()=>{composing=true});g.addEventListener('compositionend',()=>{composing=false;fit()});g.addEventListener('input',ev=>{chatDrafts.set(draftKey,g.value);if(!(ev as InputEvent).isComposing)imeComposing=false;if(!composing)fit()});fit();if(newChat)requestAnimationFrame(()=>g.focus())}
function scrollThread(){const box=el('chatThread');if(box)box.scrollTop=box.scrollHeight}
async function tasksPage(){
 const path=project.Path;
 const [result,models,defaults]=await Promise.all([api().TaskSummaries(path,archivedChats,taskOffset),api().Models(),api().Settings()]);
 tasks=result.Items;taskHasMore=result.HasMore;
 if(!newChat&&!showChats&&!activeChat&&tasks.length)activeChat=tasks[0].ID;
 const current=activeChat&&!newChat&&!showChats?await api().TaskView(path,activeChat):null;currentTask=current;
 chatModels=models||[];
 const draftKey=path+'|'+(activeChat||'new');
 const requested=modelDrafts.get(draftKey)||current?.Config?.ModelID||defaults.ModelID;
 chatModelID=chatModels.some(m=>m.ID===requested)?requested:'';
 const view=el('view');
 if(!newChat&&!showChats&&current){
  view.innerHTML='<div class="chatPage">'+chatHeader()+'<div class="thread" id="chatThread">'+threadMessages(current)+'</div><div id="runBar" class="runBar">'+threadStatus(current)+'</div>'+(current.ArchivedAt?'<p>恢复归档后可继续对话。</p>':composer(current.Status==='运行中'))+'</div>';
 }else if(!newChat&&(showChats||tasks.length)){
  showChats=true;
  const body=tasks.length?'<div class="chatList"><div class="listMeta">最近对话 · '+tasks.length+'</div>'+tasks.map(t=>'<div class="historyEntry">'+chatItem(t)+'<div class="actions">'+taskActions(t)+'</div></div>').join('')+'</div>':empty('还没有对话','从一个目标开始，Agent 会直接读写本地文件并持续记住上下文。');
  view.innerHTML='<div class="chatPage">'+chatHeader()+taskListControls()+'<div class="thread list" id="chatThread">'+body+'</div></div>';
 }else{
  view.innerHTML='<div class="chatPage">'+chatHeader()+'<div class="thread" id="chatThread">'+chatEmpty()+'</div>'+composer(false,true)+'</div>';
 }
 hydratePickers(view);
 const modelInput=el<HTMLInputElement>('chatModel');
 if(modelInput&&!showChats){
  if(requested&&!chatModelID&&chatModels.length)el('chatModel_btn').textContent='原模型已移除，请重新选择';
  modelInput.onchange=()=>{chatModelID=modelInput.value;modelDrafts.set(draftKey,chatModelID)}
 }
 schedulePoll();
 bindComposer();const send=el<HTMLButtonElement>('sendBtn');if(send)send.disabled=!!current&&current.Status==='运行中'&&!newChat;
 if(!showChats)scrollThread();
 if(current){
  const box=el('chatThread');
  box.onscroll=()=>{if(box.scrollTop<60)loadOlder().catch(report)}
 }
}
async function sendTask(){
 if(!project){report('请先选择项目');return}
 if(sending||currentTask?.Status==='运行中'&&!newChat)return;
 const box=el<HTMLTextAreaElement>('goal');if(!box)return;const goal=box.value.trim();if(!goal){report('先描述要改什么');return}
 const chosen=selectedModel();
 const path=project.Path,id=activeChat,stamp=viewIdentity(),draftKey=path+'|'+(id||'new'),incident=incidentDrafts.get(path)||'';
 const build=buildDrafts.get(path);
 sending=true;box.value='';box.style.height='';chatDrafts.delete(draftKey);
 try{
  // The mutation belongs to the captured project/session even if navigation occurs.
  const created=id?(await window.go.main.App.SendWithModel(id,goal,chosen),id):await window.go.main.App.Create({ModelID:chosen,Project:path,Goal:goal,Files:[],Skill:'',IncludeChanges:false,IncidentID:incident,BuildSource:build?.source,BuildEvidence:build?.evidence||''});
  if(!id&&buildDrafts.get(path)===build){buildDrafts.delete(path);incidentDrafts.delete(path);modelDrafts.delete(draftKey)}
  if(id&&viewIdentity()===stamp){
   await refreshMsgs().catch(report);if(viewIdentity()===stamp){scrollThread();box.focus()}return
  }
  if(viewIdentity()!==stamp)return;
  activeChat=created;newChat=false;showChats=false;archivedChats=false;await render();el<HTMLTextAreaElement>('goal')?.focus();
 }catch(e){if(!(e instanceof StaleViewError)){chatDrafts.set(draftKey,goal);if(viewIdentity()===stamp){box.value=goal;box.dispatchEvent(new Event('input'))}}throw e}finally{sending=false}
}
async function startTask(goal:string,incidentID='',draft?:BuildDraft){const path=project.Path;
 if(draft)buildDrafts.set(path,draft);else buildDrafts.delete(path);
 dialogEpoch++;dialog().close();page='tasks';newChat=true;activeChat='';showChats=false;incidentDrafts.set(path,incidentID);chatDrafts.set(path+'|new',goal);await render();el<HTMLTextAreaElement>('goal')?.focus()}
function pruneActions(){const live=new Set(Array.from(document.querySelectorAll<HTMLButtonElement>('button[data-act]'),b=>b.dataset.act));for(const key of actions.keys())if(!live.has(key))actions.delete(key)}
function schedulePoll(){
 clearTimeout(pollTimer);
 if(page==='tasks'&&!showChats&&activeChat&&currentTask?.ID===activeChat&&currentTask?.Status==='运行中'){
  pollTimer=setTimeout(()=>refreshMsgs().catch(report).finally(schedulePoll),5000)
 }
}
function taskChanged(id?:string){
 if(page!=='tasks'||(!showChats&&id&&id!==activeChat))return;
 pendingRefresh=true;
 if(dialog().open)return;
 clearTimeout(refreshTimer);
 refreshTimer=setTimeout(()=>refreshMsgs().catch(report),120)
}
async function refreshMsgs(){
 if(page!=='tasks'||!project)return;
 if(dialog().open){pendingRefresh=true;return}
 pendingRefresh=false;
 const seq=++refreshSequence,path=project.Path;
 if(showChats){await render();return}
 if(newChat||!activeChat)return;
 let t;
 try{t=await api().TaskView(path,activeChat)}catch(e){
  if(e instanceof StaleViewError&&dialog().open)pendingRefresh=true;
  throw e
 }
 if(seq!==refreshSequence)return;const previous=currentTask;currentTask=t;schedulePoll();
 const box=el('chatThread');if(box){const stick=box.scrollHeight-box.scrollTop-box.clientHeight<100,top=box.scrollTop;const tail=el('liveTail');
 const count=(previous?.MessageOffset||0)+(previous?.Messages?.length||0);
 const start=t.MessageOffset||0;
 if(!tail||count<start||count>start+t.Messages.length){box.innerHTML=threadMessages(t)}
 else{
  if(count<start+t.Messages.length)tail.insertAdjacentHTML('beforebegin',messageRows({...t,MessageOffset:count,Messages:t.Messages.slice(count-start)}));
  if(previous?.Status!==t.Status||JSON.stringify(previous?.LiveSteps)!==JSON.stringify(t.LiveSteps)){
   const opened=Array.from(tail.querySelectorAll('details'),d=>d.open);
   tail.innerHTML=liveTail(t);
   tail.querySelectorAll('details').forEach((d,i)=>{if(i<opened.length)d.open=opened[i]})
  }
 }
 box.scrollTop=stick?box.scrollHeight:top}
 const bar=el('runBar');if(bar)bar.innerHTML=threadStatus(t);
 const sendBtn=el<HTMLButtonElement>('sendBtn');if(sendBtn)sendBtn.disabled=t.Status==='运行中';
 const goal=el<HTMLTextAreaElement>('goal');if(goal&&!imeComposing)goal.placeholder=t.Status==='运行中'?'等待本轮完成…':'继续描述要改什么，例如：把分页默认值改成 20';
 pruneActions();
}
async function skillPage(){const projectPath=project?.Path;skills=await api().Skills();bindings=project?await api().Bindings(projectPath):[];const names=[...new Set(skills.map(s=>s.Name))];el('view').innerHTML=header('Skills',button('导入目录',async()=>{const p=await api().PickDirectory('选择 Skill 目录');if(p)editSkill(await api().PreviewSkill(p))})+button('新建 Skill',()=>editSkill(null),'primary'),'管理 Skill 版本及当前项目的启用状态。')+(names.length?names.map(name=>{const versions=skills.filter(s=>s.Name===name);const b=bindings.find(b=>b.Name===name);const s=versions.find(s=>s.Version===b?.Version)||versions[0];return `<article class="card"><div class="row"><h2>${esc(name)}</h2><span class="pill">${b?.Enabled?'项目已启用':'未启用'}</span></div><p>${esc(s.Description)}</p><div class="actions">${button('编辑',()=>editSkill(s))}${project?button('项目版本',()=>modal('选择项目版本',versions.map(v=>'<p>'+esc(v.Version.slice(0,12))+'　'+button('启用此版本',async()=>{await api().BindSkill(projectPath,name,v.Version,true);await done()})+'</p>').join(''))):''}${b?.Enabled?button('禁用',async()=>{await api().BindSkill(projectPath,name,b.Version,false);await render()}):''}${button('卸载',()=>confirmAction('卸载 '+name,'此操作会移除所有项目对此 Skill 的绑定。',()=>api().UninstallSkill(name)))}</div></article>`}).join(''):empty('尚未安装 Skill','导入含 SKILL.md 的目录，或直接创建项目工作说明。'))}
function editSkill(s:any){const text=s?.Document||'---\nname: my-skill\ndescription: 描述适用场景\n---\n\n';modal('编辑 Skill',area('SKILL.md','doc',text,13)+(s?.Assets?'<p>附件　'+esc(Object.keys(s.Assets).join('、')||'无')+'</p>':'')+button('预览版本',()=>{const doc=val('doc');const old=skills.find(v=>v.Name===s?.Name);modal('确认 Skill 版本',(old?'<details><summary>已安装版本</summary>'+pre(old.Document)+'</details>':'')+'<h3>待保存内容</h3>'+pre(doc)+button('保存版本',async()=>{await api().SaveSkill({Document:doc,Assets:s?.Assets||{}});await done()},'primary'))},'primary'))}
function confirmAction(title:string,text:string,fn:()=>Promise<unknown>){modal(title,'<p>'+esc(text)+'</p>'+button('确认',async()=>{await fn();await done()},'danger'))}
async function serverPage(){const projectPath=project?.Path;servers=await api().Servers();grants=project?await api().Grants(projectPath):[];el('view').innerHTML=header('MCP Servers',button('添加服务',()=>editServer(null),'primary'),'配置服务连接和项目工具权限。')+(servers.length?servers.map(s=>`<article class="card"><div class="row"><h2>${esc(s.Name)}</h2><span class="pill">${s.Connected?'已连接':'未连接'}</span></div><p class="mono">${esc(s.ID)} · ${esc(s.Transport==='stdio'?[s.Command,...s.Args||[]].join(' '):s.URL)}</p><div class="actions">${button(s.Connected?'重新连接':'测试并连接',async()=>{await api().Connect(s.ID);await render()})}${s.Connected?button('断开',async()=>{await api().Disconnect(s.ID);await render()}):''}${button('编辑',()=>editServer(s))}${button('移除',()=>confirmAction('移除服务',s.Name,()=>api().RemoveServer(s.ID)))}</div>${s.LastSuccess?'<small>最近连接　'+esc(new Date(s.LastSuccess).toLocaleString())+'</small>':''}${(s.Tools||[]).map((t:any)=>{const allowed=grants.some(g=>g.Server===s.ID&&g.Tool===t.Name&&g.Hash===t.Hash&&g.Version===s.Version);return '<details><summary>'+esc(t.Name)+(allowed?' · 已授权':'')+'</summary><p>'+esc(t.Description)+'</p>'+pre(JSON.stringify(t.Schema,null,2))+(project?button(allowed?'撤销项目授权':'授权给当前项目',async()=>{await api().Allow(projectPath,s.ID,t.Name,!allowed);await render()}):'')+'</details>'}).join('')}</article>`).join(''):empty('尚未配置 MCP Server','连接本地程序或远程服务，然后按项目选择允许调用的工具。'))}
function editServer(s:any){
 const headers=headerEditor(initialHeaders(s));
 modal('MCP Server 配置',field('名称','sname',s?.Name)+
  '<label for="transport_btn">传输</label>'+picker('transport',[['stdio','本地 stdio'],['http','Streamable HTTP']],s?.Transport||'stdio')+
  '<div id="local">'+field('可执行文件绝对路径','cmd',s?.Command)+
  area('参数（每行一个）','argv',(s?.Args||[]).join('\n'),2)+field('工作目录','cwd',s?.Dir)+
  area('环境变量（JSON 对象）','env',JSON.stringify(s?.Env||{}),2)+
  area('敏感环境变量（JSON 对象，值按 Token 保存）','secretEnv',JSON.stringify(s?.Secrets||{}),2)+'</div>'+
  '<div id="http">'+field('服务地址','url',s?.URL)+'<div id="mcpHeaders"></div></div>'+
  button('保存配置',async()=>{
   await api().SaveServer({ID:s?.ID||'',Name:val('sname'),Transport:val('transport'),Command:val('cmd'),
    Args:val('argv').split('\n').filter(Boolean),Dir:val('cwd'),Env:JSON.parse(val('env')),Secrets:JSON.parse(val('secretEnv')),
    URL:val('url'),Token:'',Headers:val('transport')==='http'?headers.read():{}});
   await done()
  },'primary'));
 headers.mount('mcpHeaders');
 const switchTransport=()=>{el('http').hidden=val('transport')!=='http';el('local').hidden=val('transport')!=='stdio'};
 el<HTMLInputElement>('transport').onchange=switchTransport;
 switchTransport()
}

function deployEnvForm(existing:any,revision:string){
 const e=existing||{};
 modal(existing?'编辑部署环境':'新增部署环境',
  field('环境名','envName',e.Name||'')+
  '<h3>Kubernetes 连接</h3>'+field('kubeconfig 路径','envKubeconfig',e.Kubeconfig||'~/.kube/config')+button('选择文件',async()=>{const f=await api().PickFile('选择 kubeconfig');if(f)el<HTMLInputElement>('envKubeconfig').value=f})+field('Kube Context（留空使用 current-context）','envKubeContext',e.KubeContext||'')+button('读取 contexts',async()=>{const list=await api().KubeContexts(val('envKubeconfig'));el('envKubeTools').innerHTML=pre(list.length?list.join('\n'):'（kubeconfig 中没有 context）')})+button('测试连接',async()=>{const info=await api().TestKubeConfig(val('envKubeconfig'),val('envKubeContext'));el('envKubeTools').innerHTML=pre(['context  '+info.Context,'集群     '+info.Cluster,'版本     '+info.Version,'命名空间 '+((info.Namespaces||[]).join(' · ')||'（无读取权限）')].join('\n'))})+'<div id="envKubeTools"></div>'+
  '<h3>部署清单</h3>'+area('YAML 清单（每行一个相对项目根目录的路径）','envManifests',(e.Manifests||[]).join('\n'),4)+
  '<small>清单保存后，每次部署可选择镜像；留空则使用 YAML 中的镜像。多容器清单请指定要替换镜像的容器。</small>'+
  field('镜像替换容器名（单容器清单可留空）','envImageContainer',e.ImageContainer||'')+
  area('可选镜像（每行一个完整镜像引用，含 @sha256:…）','envImages',(e.Images||[]).join('\n'),3)+
  '<div class="actions">'+button('保存',async()=>{await saveDeployEnv(existing,revision);await done('部署环境已保存')},'primary')+'</div>');
}
async function saveDeployEnv(existing:any,revision:string){const projectPath=project?.Path;
 const name=val('envName').trim();
 if(!name)throw '环境名不能为空';
 const edit={Name:name,ImageContainer:val('envImageContainer').trim(),Images:val('envImages').split('\n').map(x=>x.trim()).filter(Boolean),Kubeconfig:val('envKubeconfig').trim(),KubeContext:val('envKubeContext').trim(),Manifests:val('envManifests').split('\n').map((x:string)=>x.trim()).filter(Boolean)};
 await api().SaveDeployment(projectPath,revision,existing?.Name||'',edit);
}
function deployEnvCard(e:any,revision:string){
 const lines=['连接 '+((e.Kubeconfig||'默认'))+(e.KubeContext?' · '+e.KubeContext:''),
  (e.Namespace&&e.Workload)?'工作负载 '+e.Namespace+'/'+e.Workload+' · '+e.Container:'',
  e.Manifests&&e.Manifests.length?'清单 '+e.Manifests.join('、'):'',
  ''].filter(Boolean);
 return '<div class="card"><div class="row"><h3>'+esc(e.Name)+'</h3><span class="pill">'+esc(e.WorkloadKind||'')+'</span></div>'+pre(lines.join('\n'))+'<div class="actions">'+button('部署',()=>releasePreview(e.Name),'primary')+button('编辑',()=>deployEnvForm(e,revision))+'</div></div>';
}
async function platformSettings(initial:any){const projectPath=project?.Path;
 const p=initial&&initial.Repository!==undefined?initial:await api().Platform(projectPath);
 const ci=p.CI||{};const provider=isJenkinsCI(ci)?'jenkins':'github';
 const repoFields='<h3>代码仓库</h3>'+field('GitHub 仓库（owner/repo）','repo',p.Repository||'')+secret('GitHub Token','githubKey',p.GitHubToken||'')+field('Job / 工作流文件名（如 build.yml）','ciWorkflow',ci.Workflow||'')+'<small>工作流需在 GitHub 启用 workflow_dispatch，脚本由 CI 平台维护。</small>';
 const draft=()=>{
  const provider=val('ciProvider'),github=provider==='github';
  return {Revision:p.Revision,Repository:github?val('repo').trim():'',GitHubToken:github?val('githubKey'):'',CI:{
   Provider:provider,Ref:val('ciRef'),Workflow:github?val('ciWorkflow'):'',
   ...(!github?{URL:val('jenkinsUrl'),Job:val('jenkinsJob'),User:val('jenkinsUser'),Token:val('jenkinsKey'),Multibranch:checked('jenkinsMultibranch'),BranchParam:val('jenkinsBranchParam')}:{})
  }}
 };
 modal('CI 平台连接',
  '<label for="ciProvider_btn">CI 平台（只用于构建与流水线检查）</label>'+picker('ciProvider',[['github','GitHub Actions'],['jenkins','Jenkins']],provider)+
  '<div id="repoCI">'+repoFields+'</div>'+
  '<div id="jenkinsCI"><h3>Jenkins</h3>'+field('Jenkins 地址（如 https://ci.example.com/jenkins）','jenkinsUrl',ci.URL||'')+field('Job 名称 / 路径（如 team/service，多分支不含分支名）','jenkinsJob',ci.Job||'')+field('Jenkins 用户名（API Token 认证需要）','jenkinsUser',ci.User||'')+secret('API Token','jenkinsKey',ci.Token||'')+check('多分支 Pipeline（触发时按输入分支选择子作业）','jenkinsMultibranch',!!ci.Multibranch)+field('普通 Job 的分支参数名（须与 Jenkins 参数一致）','jenkinsBranchParam',ci.BranchParam||'BRANCH')+'</div>'+
  field('默认分支或 Tag','ciRef',ci.Ref||'main')+'<div class="actions">'+probeButton(()=>api().TestCI(draft()))+button('保存 CI 配置',async()=>{await api().SaveCI(projectPath,draft());await done('CI 连接已保存')},'primary')+'</div>'+probeResult);
 const sync=()=>{invalidateProbe();const jenkins=val('ciProvider')==='jenkins';el('jenkinsCI').hidden=!jenkins;el('repoCI').hidden=jenkins};
 el<HTMLInputElement>('ciProvider').onchange=sync;sync();
}
async function inspectBuild(input:string){const projectPath=project?.Path;
 const ci=await api().InspectCI(projectPath,input);
 modal('构建结果', '<div class="row"><h3>'+esc(ci.Run.name||ci.Run.display_title||input)+'</h3><span class="pill">'+esc(stateText(ci.Run.conclusion||ci.Run.status))+'</span></div>'+pre([ci.Run.head_sha,...ci.Notes||[],...ci.Failures||[],...(ci.Artifacts||[]).map((a:any)=>'制品：'+a.name)].join('\n'))+'<div class="actions">'+button('查看日志',()=>showBuildLogs(input))+button('刷新结果',()=>inspectBuild(input))+((ci.Failures||[]).some((f:string)=>f.includes('疑似基础设施故障'))?button('重试失败作业',()=>confirmAction('重试 CI 作业',ci.Run.head_sha,()=>api().RetryCI(projectPath,input,ci.Run.head_sha))):'')+(ci.Run.conclusion==='success'?button('选择部署环境',()=>chooseDeployment(ci.Run.html_url||input),'primary'):button('创建修复任务',()=>prepareRepair(ci,input),'primary'))+'</div>');
}
async function prepareRepair(ci:any,input:string){
 const run=ci.Run;
 const source={URL:run.html_url||input,Branch:run.head_branch||'',SHA:run.head_sha||''};
 let logs=[],warning='';
 try{logs=await api().BuildLogs(project.Path,source.URL)||[]}
 catch(e){if(e instanceof StaleViewError)throw e;warning='未能读取日志，可仅使用失败摘要。'}
 reviewEvidence({source,evidence:evidenceText(ci.Failures||[],logs)},true,warning)
}
function reviewEvidence(draft:BuildDraft,create=false,warning=''){
 const s=draft.source;
 const goal='排查构建 '+s.URL+'\n'+[s.Branch,s.SHA].filter(Boolean).join(' · ')+'\n定位失败原因，修复并验证。';
 modal('核对构建证据',pre([s.URL,s.Branch,s.SHA,warning].filter(Boolean).join('\n'))+
  '<p>日志可能包含敏感信息。请检查或清空片段，发送后会写入会话并提供给模型。</p>'+
  area('失败摘要及日志节选','buildEvidence',draft.evidence,10)+
  button(create?'带入新对话':'保存片段',async()=>{
   draft.evidence=val('buildEvidence');
   if(!create)return done();
   if(chatDrafts.get(project.Path+'|new')?.trim()){
    modal('替换新对话草稿',pre('当前项目已有未发送的草稿。继续将替换草稿及关联证据。')+button('替换草稿',()=>startTask(goal,'',draft)));return
   }
   await startTask(goal,'',draft)
  },'primary'))
}
async function chooseDeployment(source:string){
 const p=await api().Platform(project.Path);
 const targets=deploymentTargets(p.Environments);
 modal('选择部署环境',pre(source)+(targets.length?
  '<div class="actions">'+targets.map(e=>button(e.Name,()=>releasePreview(e.Name,source))).join('')+'</div>':
  empty('暂无部署环境','先配置 Kubernetes 连接与部署目标。',button('前往部署',()=>{page='deploy';return done()}))))
}
async function rebuild(source:BuildSource){
 const path=project.Path;
 page='build';
 const loading=render(),stamp=viewIdentity();
 await loading;
 if(viewIdentity()!==stamp||dialog().open)return;
 const p=await api().Platform(path),ci=p.CI||{};
 if(!(isJenkinsCI(ci)?ci.URL&&ci.Job:p.Repository&&ci.Workflow))return platformSettings(p);
 const target=isJenkinsCI(ci)?ci.URL+' · '+ci.Job:p.Repository+' · '+ci.Workflow;
 triggerBuildDialog(path,ci,source.Branch,'当前 CI 目标 '+target+'。请先核对 Diff，确认改动已推送到远端分支。本地修改不会自动提交。')
}
function showBuildLogs(input:string){
 const path=project.Path,view=viewIdentity();
 let busy=false,timer:ReturnType<typeof setTimeout>;
 const active=()=>historyRows.some(r=>(r.html_url||String(r.id))===input&&running(r));
 async function refresh(){
  if(busy||viewIdentity()!==view||dialogEpoch!==epoch||!dialog().open)return;
  clearTimeout(timer);busy=true;
  try{
   const logs=await api().BuildLogs(path,input)||[];
   const list=el('logRows');
   logs.forEach((log:any,i:number)=>{
    let row=list.children[i] as HTMLDetailsElement;
    if(!row){
     row=document.createElement('details');row.open=true;
     row.append(document.createElement('summary'),document.createElement('pre'));list.append(row)
    }
    const text=log.Problem||log.Text||'暂无日志，构建可能尚未开始';
    const title=row.querySelector('summary')!,pre=row.querySelector('pre')!;
    const stick=pre.scrollHeight-pre.scrollTop-pre.clientHeight<60;
    if(title.textContent!==log.Name){title.textContent=log.Name;pre.textContent=''}
    const old=pre.textContent||'';
    if(text.startsWith(old)){if(text.length>old.length)pre.append(text.slice(old.length))}
    else pre.textContent=text;
    if(stick)pre.scrollTop=pre.scrollHeight
   });
   while(list.children.length>logs.length)list.lastElementChild!.remove();
   el('logHint').textContent=active()?'构建进行中，每 10 秒刷新日志':logs.length?'':'暂无日志';
   if(active())timer=setTimeout(()=>refresh().catch(report),10000)
  }finally{busy=false}
 }
 modal('构建日志','<div class="actions">'+button('刷新日志',refresh)+'<small id="logHint">正在读取…</small></div><div id="logRows"></div>');
 const epoch=dialogEpoch;
 dialog().classList.add('wide');
 return refresh()
}
function buildRows(rows:any[]){
 const body=rows.map(r=>{
  const ref=r.html_url||String(r.id),name=r.display_title||r.name;
  const title='#'+r.id+(name&&name!=='#'+r.id?' · '+name:'');
  return runRow(r,title,button('结果',()=>inspectBuild(ref))+button('日志',()=>showBuildLogs(ref)))
 }).join('');
 return historyTable('构建 / 分支',queueRows()+body,'暂无构建记录')
}
function pipelineRows(rows:any[]){
 return historyTable('流水线 / 分支',queueRows()+rows.map((r,i)=>{
  const number='#'+(r.id??r.number??i+1),name=r.display_title||r.name||r.title||r.display_name;
  const title=name===number?number:(name||'流水线')+' '+number;
  return runRow(r,title,button('查看详情',()=>modal(title,pre(JSON.stringify(r,null,2)))))
 }).join(''),'暂无流水线记录')
}
let historyTimer:ReturnType<typeof setTimeout>,historySeq=0,historyRows:any[]=[];
type JenkinsWatch={id:number,branch:string,number:number,state:string,failedSince?:number};
const queuesByJob=new Map<string,Map<number,JenkinsWatch>>();
let queues=new Map<number,JenkinsWatch>();
function queueKey(path:string,ci:any){
 return JSON.stringify([path,ci.URL,ci.Job,!!ci.Multibranch])
}
function queueRows(){
 return [...queues.values()].reverse().filter(q=>q.state!=='running').map(q=>
  historyRow('队列 #'+q.id+(q.number?' → 构建 #'+q.number:''),q.branch,q.state,'','')
 ).join('')
}
function trackJenkins(branch:string,location:string,target=queues){
 const id=Number(/\/queue\/item\/(\d+)\/?$/.exec((location||'').split(/[?#]/,1)[0])?.[1]);
 if(Number.isSafeInteger(id)&&id>0){
  target.set(id,{id,branch,number:0,state:'排队中'});
  if(target!==queues)return id;
  const box=el(page==='build'?'buildRuns':'pipelineRuns');
  box.innerHTML=page==='build'?buildRows(historyRows):pipelineRows(historyRows);
  pruneActions()
 }else{
  if(target!==queues)return;
  notifyUser('Jenkins 已受理，但未返回有效队列 ID，无法精确跟踪。请核对构建历史。','warn')
 }
 clearTimeout(historyTimer);historySeq++;
 historyTimer=setTimeout(loadBuildRuns,2200);
 return id
}

// A fast build may already be in history before its queue item is read.
// Check queue_id first and never infer a Jenkins match from a branch name.
async function reconcileQueues(client:any,path:string,rows:any[],seq:number){
 const matches=await Promise.all([...queues.values()].map(async q=>{
  const exact=rows.find(r=>r.queue_id===q.id);
  if(exact)return {q,item:{Run:exact,State:exact.status}};
  try{
   const item=currentPipeline?await client.PipelineQueue(path,currentPipeline.ID,currentPipeline.Revision,q.id,q.branch,q.number):await client.JenkinsQueue(path,q.id,q.branch,q.number);
   return {q,item}
  }
  catch(e){if(e instanceof StaleViewError)throw e;return {q,item:{State:'error',error:String(e)}}}
 }));
 if(seq!==historySeq)throw new StaleViewError();
 const notices:string[]=[];
 for(const {q,item} of matches){
  const r=item.Run;
  if(r){
   if(!rows.some(row=>row.queue_id===q.id)){
    const idx=rows.findIndex(row=>runKey(row)===runKey(r));
    if(idx<0)rows.push(r);else rows[idx]=r
   }
   q.failedSince=undefined;q.number=r.id;q.state='running';
   if(!running(r)){
    queues.delete(q.id);
    notices.push('队列 #'+q.id+' → 构建 #'+r.id+' · '+stateText(runState(r)))
   }
  }else if(item.State==='cancelled'){
   queues.delete(q.id);notices.push('队列 #'+q.id+' 已取消')
  }else if(item.State==='queued'){
   q.failedSince=undefined;q.state='排队中'
  }else{
   q.number=item.Number||q.number;
   q.state=item.State==='starting'?'等待构建记录':item.State==='missing'?'队列记录已过期，正在核对历史':'队列查询失败，正在重试';
   q.failedSince??=Date.now();
   if(Date.now()-q.failedSince>=120000){
    queues.delete(q.id);notices.push('队列 #'+q.id+' 无法确认，请手动核对历史。'+(item.error||''))
   }
  }
 }
 if(matches.length)rows.sort((a,b)=>Date.parse(b.created_at)-Date.parse(a.created_at)||b.id-a.id);
 return notices
}
let pendingRun:{branch:string,known:Set<string>,until:number}|undefined;
function resetHistory(){
 clearTimeout(historyTimer);historySeq++;historyRows=[];pendingRun=undefined;currentPipeline=undefined;queues=new Map()
}
function trackSubmission(branch:string){
 pendingRun={branch,known:new Set(historyRows.map(runKey)),until:Date.now()+120000};
 clearTimeout(historyTimer);historySeq++;
 historyTimer=setTimeout(loadBuildRuns,2200)
}
async function loadBuildRuns(){
 if(!project||!['build','pipeline'].includes(page))return;
 clearTimeout(historyTimer);
 const path=project.Path,seq=++historySeq,build=page==='build',box=el(build?'buildRuns':'pipelineRuns');
 let delay=0;
 try{
  const client=scopedClient(window.go.main.App,viewIdentity);
  const tracking=queues.size>0;
  if(!build&&(!currentPipeline||currentPipeline.Kind==='http'&&currentPipeline.HTTP?.WebhookOnly))return;
  let rows:any[],historyError='';
  try{rows=(await (build?client.BuildRuns(path):client.PipelineRuns(path,currentPipeline!.ID,currentPipeline!.Revision)))||[]}
  catch(e){
   if(!tracking||e instanceof StaleViewError)throw e;
   historyError='历史列表暂时不可用，已单独查询队列。'+String(e);
   rows=historyRows.filter(r=>!queues.has(r.queue_id))
  }
  if(seq!==historySeq)return;
  const messages=tracking?await reconcileQueues(client,path,rows,seq):[];
  if(seq!==historySeq)return;
  const watch=pendingRun;
  const hit=watch&&rows.find(r=>!watch.known.has(runKey(r))&&(!watch.branch||!(r.head_branch||r.branch||r.ref)||[r.head_branch,r.branch,r.ref].includes(watch.branch)));
  if(watch&&!hit&&Date.now()>=watch.until){
   notifyUser('两分钟内未找到匹配记录，请手动刷新历史核对结果。','warn')
  }
  if(hit||watch&&Date.now()>=watch.until)pendingRun=undefined;
  const finished=rows.find(r=>!running(r)&&historyRows.some(prev=>runKey(prev)===runKey(r)&&running(prev)));
  if(!tracking&&(finished||hit&&runState(hit)&&!running(hit))){
   const r=finished||hit;
   messages.push((build?'构建':'流水线')+' #'+(r.id??r.number??r.name??'')+' · '+stateText(runState(r)))
  }
  if(messages.length){
   const message=messages.join('，');
   notifyUser(message,/失败|错误|超时/i.test(message)?'error':/已取消|无法确认/i.test(message)?'warn':'info');
   if(document.hidden&&typeof Notification!=='undefined'&&Notification.permission==='granted'){
    try{new Notification('DevOps Agent',{body:message})}catch{}
   }
  }
  historyRows=rows;
  delay=pendingRun||[...queues.values()].some(q=>q.state!=='running')||rows.some(queued)?5000:rows.some(running)?10000:0;
  box.innerHTML=(historyError?'<p class="danger">'+esc(historyError)+'</p>':'')+(pendingRun?'<small>等待新记录，正在自动刷新…</small>':'')+(build?buildRows(rows):pipelineRows(rows));
  pruneActions()
 }catch(e){
  if(seq!==historySeq||e instanceof StaleViewError)return;
  if(!historyRows.length)box.innerHTML='<p class="danger">'+esc(e)+'</p>';
  else notifyUser('历史刷新失败，保留上次结果。'+String(e),'error')
  if(queues.size||pendingRun&&Date.now()<pendingRun.until||historyRows.some(running))delay=10000
 }
 if(delay&&seq===historySeq)historyTimer=setTimeout(loadBuildRuns,delay)
}
function triggerBuildDialog(projectPath:string,ci:any,branch=ci.Ref||'main',hint=''){
 let submitting=false;
 modal('触发构建',(hint?pre(hint):'')+field('分支名','buildRef',branch)+'<div class="actions">'+button('触发构建',async()=>{
  if(submitting)return;
  const ref=val('buildRef').trim();if(!ref)throw '请输入分支名';
  submitting=true;
  try{
   const original=dialogEpoch,origin=viewIdentity(),target=queues;
   const location=await window.go.main.App.TriggerBuild(projectPath,ref,{});
   const queueID=isJenkinsCI(ci)?trackJenkins(ref,location,target):null;
   if(origin!==viewIdentity())return;
   if(!isJenkinsCI(ci))trackSubmission(ref);
   if(original===dialogEpoch&&dialog().open){dialogEpoch++;dialog().close()}
   if(!isJenkinsCI(ci)||queueID)notifyUser('分支 '+ref+' 已提交'+(queueID?'到队列 #'+queueID:''),'success')
  }catch(e){submitting=false;if(project?.Path===projectPath&&page==='build')throw e}
 },'primary')+'</div>');
}
async function buildPage(){const projectPath=project?.Path;
 const p=await api().Platform(projectPath),ci=p.CI||{},jenkins=isJenkinsCI(ci);
 if(jenkins){
  const key=queueKey(projectPath,ci);
  queues=queuesByJob.get(key)||new Map();
  queuesByJob.set(key,queues)
 }
 const configured=jenkins?ci.URL&&ci.Job:p.Repository&&ci.Workflow;
 el('view').innerHTML=header('构建',button('CI 连接',()=>platformSettings(p))+button('触发构建',()=>configured?triggerBuildDialog(projectPath,ci):platformSettings(p),'primary'), configured?(jenkins?'Jenkins · '+ci.Job:'GitHub Actions · '+p.Repository+' / '+ci.Workflow):'配置 CI 连接和 Job 后，输入分支即可触发构建。')+
 '<div class="row"><h2>构建历史</h2>'+button('刷新',loadBuildRuns)+'</div><div id="buildRuns" class="card historyPanel"><p>正在读取…</p></div>';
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
  r.SourceRun?'来源构建 '+r.SourceRun:'',
  r.SourceSHA?'来源提交 '+r.SourceSHA:'',
  r.Started?'开始 '+fmtTime(r.Started):'',
  r.Finished?'完成 '+fmtTime(r.Finished):'',
  r.Problem||'',
 ...(r.Resources||[]).map((x:any)=>x.Resource+' · '+x.State+(x.Problem?' · '+x.Problem:''))
 ].filter(Boolean);
 const title=r.Environment+' · '+r.Kind;
 const meta=[r.Problem,r.Namespace&&r.Workload?r.Namespace+'/'+r.Workload:r.Cluster,r.Image||r.Digest].filter(Boolean).join(' · ');
 const actions=button('详情',()=>modal(title,pre(lines.join('\n'))+releaseActions(r)))+button(r.State==='待授权'?'查看审批':'核对集群状态',async()=>{if(r.State==='待授权'){releaseApproval(r);return}await verifyDeployment(r.ID)} );
 return historyRow(title,meta,r.State,r.Started,actions)

}
const selectedPipelines=new Map<string,string>();
let currentPipeline:Pipeline|undefined;
async function pipelinePage(){
 const path=project.Path;
 const [items,p]:[Pipeline[],any]=await Promise.all([api().Pipelines(path),api().Platform(path)]);
 const d=items.find(v=>v.ID===selectedPipelines.get(path))||items[0];
 currentPipeline=d;
 const edit=(item?:Pipeline)=>editPipeline({
  modal,button,probeButton,probeResult,
  test:draft=>api().CheckPipeline(path,draft),
  save:async draft=>{
   const id=await api().SaveDefinition(path,draft);
   selectedPipelines.set(path,id);
   await done('流水线已保存')
  }
 },p,isJenkinsCI(p.CI),item);
 const add=button('新增流水线',()=>edit(),d?'':'primary');
 const view=el('view');
 if(!d){
  view.innerHTML=header('流水线')+empty('尚未添加流水线','复用项目的 Jenkins 或 GitHub Actions 连接，或使用自定义 Webhook。',add);
  return
 }
 const webhook=d.Kind==='http'&&d.HTTP.WebhookOnly;
 const useBranch=d.Kind!=='http'||!d.HTTP.Body||d.HTTP.Body.includes('{{branch}}');
 if(d.Kind==='jenkins'){
  const key=queueKey(path,{URL:d.Source,Job:d.Target,Multibranch:d.Multibranch});
  queues=queuesByJob.get(key)||new Map();
  queuesByJob.set(key,queues)
 }
 const trigger=()=>{
  let busy=false;
  const params=Object.entries(d.Inputs||{});
  modal('触发流水线 · '+d.Name,pre(pipelineTarget(d))+
   (useBranch?field(d.Kind==='http'?'分支名（可选）':'分支名','pipelineBranch',d.Ref):'<p>此请求模板未使用分支参数。</p>')+
   params.map(([key,value],i)=>field(esc(key),'param'+i,value)).join('')+
   '<div class="actions">'+button('确认触发',async()=>{
    if(busy)return;
    const branch=useBranch?val('pipelineBranch').trim():'';
    if(!branch&&d.Kind!=='http')throw '请输入分支名';
    const inputs=Object.fromEntries(params.map(([key],i)=>[key,val('param'+i)]));
    const target=queues,origin=viewIdentity(),epoch=dialogEpoch;
    busy=true;
    try{
     const location=await window.go.main.App.RunPipeline(path,d.ID,d.Revision,branch,inputs);
     const queueID=d.Kind==='jenkins'?trackJenkins(branch,location,target):null;
     if(origin!==viewIdentity())return;
     if(epoch===dialogEpoch&&dialog().open){dialogEpoch++;dialog().close()}
     if(!webhook&&d.Kind!=='jenkins')trackSubmission(branch);
     if(d.Kind!=='jenkins'||queueID)notifyUser(d.Name+' 已提交'+(queueID?'到队列 #'+queueID:''),'success')
    }catch(e){busy=false;if(origin===viewIdentity()&&epoch===dialogEpoch)throw e}
   },'primary')+'</div>')
 };
 const remove=()=>confirmAction('删除流水线','仅移除本项目的「'+d.Name+'」配置，不会删除远端作业或历史记录。',()=>api().DeletePipeline(path,d.ID,d.Revision));
 view.innerHTML=header('流水线',add+button('触发流水线',trigger,'primary'))+
  '<div class="row"><div class="pipelineSelect">'+picker('activePipeline',items.map(v=>[v.ID,v.Name]),d.ID)+'</div><div class="actions">'+
  button('编辑',()=>edit(d))+button('删除',remove,'danger')+'</div></div>'+
  '<p class="pipelineTarget">'+esc(pipelineTarget(d))+'</p>'+
  (webhook?empty('仅触发模式','此 Webhook 不查询执行结果。可在编辑中启用远程执行历史。'):
   '<div class="row"><h2>流水线历史</h2>'+button('刷新',loadBuildRuns)+'</div><div class="card historyPanel" id="pipelineRuns">正在读取…</div>');
 hydratePickers(view);
 el('activePipeline').onchange=()=>{selectedPipelines.set(path,val('activePipeline'));render().catch(report)};
 if(!webhook)await loadBuildRuns()
}
async function deployPage(){const projectPath=project?.Path;
 const p=await api().Platform(projectPath);const releases=await api().Releases(projectPath);
 const depEnvs=deploymentTargets(p.Environments);

 el('view').innerHTML=header('部署',button('新增部署环境',()=>deployEnvForm(null,p.Revision),'primary'),'通过 Kubernetes 发布或回退工作负载。')+
 (depEnvs.length?'<div class="environmentGrid">'+depEnvs.map((env:any)=>deployEnvCard(env,p.Revision)).join('')+'</div>':empty('尚未登记部署环境','点击右上角“新增部署环境”，填写环境名与 Kubernetes 连接。'))+
 (depEnvs.length?'<div class="card"><h2>发布</h2><label for="opEnv_btn">目标环境</label>'+picker('opEnv',depEnvs.map((e:any)=>[e.Name,e.Name+(e.Namespace?' · '+e.Namespace+'/'+e.Workload:'')+((e.KubeContext||e.Kubeconfig)?' @'+(e.KubeContext||'current-context'):'')]))+'<div class="actions">'+button('准备发布或回退',()=>releasePreview(val('opEnv')))+'</div></div>':'')+
 '<div class="row"><h2>部署历史</h2>'+button('刷新',render)+'</div><div class="card historyPanel">'+historyTable('环境 / 操作',releases.map(releaseCard).join(''),'暂无部署记录')+'</div>';hydratePickers(el('view'))
}
function smartInvestigation(o:any,release?:any){
 const path=project.Path;
 openInvestigation({api,button,modal,path,config:o,environment:release?.Environment,show:async v=>{
  if(page==='ops'){
   const loading=render(),stamp=viewIdentity(),epoch=dialogEpoch;
   await loading;
   if(viewIdentity()!==stamp||epoch!==dialogEpoch||!dialog().open)return
  }
  showIncident(v,release)
 }})
}
async function opsPage(){const projectPath=project?.Path;
 const history=await api().Incidents(projectPath);
 const o=await api().Observability(projectPath);const envs=(o.Environments||[]).filter((e:any)=>(e.Checks||[]).length>0);
 const tools=button('观测配置',()=>observabilitySettings(o))+button('排查规则',()=>observationRules(o))+(o.Connections?.length?button('智能排查',()=>smartInvestigation(o),'primary'):'');
 el('view').innerHTML=header('运维',tools,'只读排查 Grafana、Elasticsearch、Prometheus 和 Loki 中的运行数据。')+
 (envs.length?'<div class="card"><h2>环境运行排查</h2><label for="opEnv_btn">目标环境</label>'+picker('opEnv',envs.map((e:any)=>[e.Name,e.Name+' · '+e.Service+' · '+((e.Checks||[]).length)+' 项检查']))+'<div class="actions">'+button('开始排查',async()=>{const v=await api().Investigate(projectPath,val('opEnv'));await render();showIncident(v)},'primary')+'</div><small>'+envs.map((e:any)=>esc(e.Name)+(e.Deploy?'（含发布目标）':'（仅观测）')).join('　')+'</small></div>':empty('暂无固定排查规则',o.Connections?.length?'已保存 '+o.Connections.length+' 个连接。可直接智能排查，或配置固定规则。':'先添加观测连接，即可使用智能排查。'));
 const rows=history.map((v:any)=>historyRow(v.Environment,v.Summary,stateText(v.Verdict),v.Started,button('查看证据',()=>showIncident(v)))).join('');
 el('view').insertAdjacentHTML('beforeend','<div class="row"><h2>排查历史</h2>'+button('刷新',render)+'</div><div class="card historyPanel">'+historyTable('环境 / 结论',rows,'暂无排查记录')+'</div>');
 hydratePickers(el('view'));
}
let obsDraft:any=null,obsProjectPath="";
const obsKinds:any={grafana:'Grafana',elasticsearch:'Elasticsearch',prometheus:'Prometheus',loki:'Loki'};
const obsCheckKinds:any={metric:'指标',log:'日志',change:'变更',version:'版本'};

function observationRules(o:any){const projectPath=project.Path;
 obsProjectPath=projectPath;obsDraft=JSON.parse(JSON.stringify({Revision:o.Revision,Connections:o.Connections||[],Environments:(o.Environments||[]).map((e:any)=>({...e,Labels:e.Labels||{},Checks:e.Checks||[],Recovery:e.Recovery||[]}))}));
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
function observabilitySettings(o:any){
 const path=project.Path;
 const entry=(conn:any,original:string)=>({original,conn:{...conn},headers:headerEditor(initialHeaders(conn),
  conn.Kind==='elasticsearch'?'例如 Authorization，值填 ApiKey 加空格和编码后的 API Key':
  conn.Kind==='loki'?'可填写 Authorization 和多租户请求头 X-Scope-OrgID':undefined)});
 const entries=(o.Connections||[]).map((conn:any)=>entry(conn,conn.ID));
 const read=(i:number,validate=true)=>{
  const prefix='oc'+i+'_';
  return {...entries[i].conn,ID:val(prefix+'ID').trim(),Name:val(prefix+'Name').trim(),URL:val(prefix+'URL').trim(),Token:'',Headers:validate?entries[i].headers.read():{}}
 };
 function sync(validate=false){
  entries.forEach((item:any,i:number)=>{item.conn=read(i,validate)})
 }
 function add(kind:string){
  sync();
  let id=kind,n=2;
  while(entries.some((item:any)=>item.conn.ID===id))id=kind+'-'+n++;
  const conn:any={ID:id,Name:obsKinds[kind],Kind:kind,URL:'',Token:''};
  if(kind==='grafana')conn.Grafana={OrgID:0,Datasources:[]};
  if(kind==='elasticsearch')conn.Elastic={Index:'logs-*',TimeField:'@timestamp',MessageFields:['message'],LevelField:'level',ServiceField:'service',EnvironmentField:'environment',Auth:'apikey'};
  entries.push(entry(conn,''));
  draw();
  el('oc'+(entries.length-1)+'_URL').focus()
 }
 function remove(i:number){
  const original=entries[i].original;
  if(original&&o.Environments?.some((e:any)=>e.Checks?.some((c:any)=>c.Connection===original)))throw '该连接仍在使用，请先在排查规则中更换或移除引用。';
  sync();entries.splice(i,1);draw()
 }
 async function save(){
  sync(true);
  const renamed=new Map<string,string>();
  const connections=entries.map(({original,conn}:any)=>{
   if(!conn.ID)throw '请填写连接 ID';
   if(original&&original!==conn.ID)renamed.set(original,conn.ID);
   return conn
  });
  const environments=(o.Environments||[]).filter((e:any)=>e.Checks?.some((c:any)=>renamed.has(c.Connection)))
   .map((e:any)=>({...e,Checks:e.Checks.map((c:any)=>({...c,Connection:renamed.get(c.Connection)??c.Connection}))}));
  await api().SaveObservability(path,{Revision:o.Revision,Connections:connections,Environments:environments});
  await done('观测配置已保存')
 }
 function card({conn}:any,i:number){
  const prefix='oc'+i+'_';
  const test=probeButton(async()=>{
   const c=read(i);
   const catalog=await api().DiscoverObservation(c);
   return discoverySummary(c.ID,catalog)
  },'测试并发现');
  return '<article class="card"><div class="row"><h3>'+esc(obsKinds[conn.Kind]||conn.Kind)+'</h3><div class="actions">'+test+button('删除',()=>remove(i))+'</div></div>'+
   '<div class="obsGrid">'+obsInput('连接 ID',prefix+'ID',conn.ID)+obsInput('名称',prefix+'Name',conn.Name)+
   '</div>'+field('URL 地址',prefix+'URL',conn.URL,'url')+'<div id="'+prefix+'Headers"></div></article>'
 }
 function draw(){
  modal('观测配置','<div class="actions">'+Object.keys(obsKinds).map(k=>button('＋ '+obsKinds[k],()=>add(k))).join('')+'</div>'+
   (entries.map(card).join('')||'<p>选择上方平台添加连接。</p>')+probeResult+
   '<div class="actions">'+button('保存观测配置',save,'primary')+'</div>');
  entries.forEach((item:any,i:number)=>item.headers.mount('oc'+i+'_Headers'));
  pruneActions()
 }
 draw()
}
function obsPickConn(kind:string){const allowed=kind==='log'?['grafana','elasticsearch','loki']:['grafana','prometheus'];return (obsDraft.Connections||[]).find((c:any)=>allowed.includes(c.Kind))?.ID||''}
function obsPickDS(conn:any,kind:string){const want=kind==='log'?'loki':'prometheus';const ds=conn?.Grafana?.Datasources||[];return ds.find((d:any)=>d.Type===want)?.UID||want}
function obsUniqueCheckID(env:any){let n=1;while((env.Checks||[]).some((c:any)=>c.ID==='check-'+n))n++;return 'check-'+n}
function obsCheckCard(c:any,ei:number,ci:number){
 const p='eck'+ei+'_'+ci;
 const conns=obsDraft.Connections||[];
 const conn=conns.find((x:any)=>x.ID===c.Connection);
 const allowedKinds=c.Kind==='log'?['grafana','elasticsearch','loki']:['grafana','prometheus'];
 const connOpts:any[]=[['','（未选择）']].concat(conns.filter((x:any)=>allowedKinds.includes(x.Kind)).map((x:any)=>[x.ID,x.ID+' · '+(obsKinds[x.Kind]||x.Kind)]));
 const sev:any[]=[['critical','critical'],['warn','warn'],['info','info']];
 const cmp:any[]=[['baseline','对比基线'],['none','不比较']];
 let body='';
 if(c.Kind!=='change'){
  body+='<div class="obsGrid">'+obsSelect('连接',p+'_Connection',c.Connection,connOpts,'data-obs-conn="1"')+obsSelect('严重级别',p+'_Severity',c.Severity||'warn',sev)+obsSelect('比较',p+'_Compare',c.Compare||'baseline',cmp)+'</div>';
  if(conn?.Kind==='grafana')body+=obsInput('Grafana 数据源 UID',p+'_Datasource',c.Datasource||obsPickDS(conn,c.Kind));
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
function obsAddEnv(){obsSync();let n=(obsDraft.Environments||[]).length+1,name='env-'+n;while((obsDraft.Environments||[]).some((e:any)=>e.Name===name))name='env-'+(++n);obsDraft.Environments.push({Name:name,Service:'',WindowMinutes:10,Labels:{},Checks:[],Recovery:[],AllowAgent:false,AllowAdhoc:false});obsRender()}
function obsAddCheck(ei:number,kind:string){obsSync();const env=obsDraft.Environments[ei];const c:any={ID:obsUniqueCheckID(env),Title:obsCheckKinds[kind],Kind:kind,Severity:kind==='version'?'critical':kind==='log'||kind==='change'?'info':'warn',Compare:kind==='change'?'none':'baseline'};if(kind!=='change'){c.Connection=obsPickConn(kind);const conn=(obsDraft.Connections||[]).find((x:any)=>x.ID===c.Connection);if(conn?.Kind==='grafana')c.Datasource=obsPickDS(conn,kind);if(kind==='metric'){c.Unit='';c.Reduce=''}}env.Checks.push(c);obsRender()}
function obsSync(){
 if(!obsDraft)return;
 (obsDraft.Environments||[]).forEach((e:any,i:number)=>{
  e.Name=obsRead('oe'+i+'_Name');e.Service=obsRead('oe'+i+'_Service');e.WindowMinutes=Number(obsRead('oe'+i+'_WindowMinutes'))||0;e.Labels=obsParseLabels(obsRead('oe'+i+'_Labels'));e.AllowAgent=obsChecked('oe'+i+'_AllowAgent');e.AllowAdhoc=obsChecked('oe'+i+'_AllowAdhoc');
  (e.Checks||[]).forEach((c:any,j:number)=>{
   const p='eck'+i+'_'+j;c.ID=obsRead(p+'_ID');c.Title=obsRead(p+'_Title');
   if(c.Kind!=='change'){c.Connection=obsRead(p+'_Connection');c.Severity=obsRead(p+'_Severity');c.Compare=obsRead(p+'_Compare');c.Query=obsRead(p+'_Query');if(document.getElementById(p+'_Datasource'))c.Datasource=obsRead(p+'_Datasource')}
   if(c.Kind==='metric'){c.Min=obsNum(p+'_Min');c.Max=obsNum(p+'_Max');c.Unit=obsRead(p+'_Unit');c.Reduce=obsRead(p+'_Reduce')}else{delete c.Min;delete c.Max;delete c.Unit;delete c.Reduce}
  });
  e.Recovery=(e.Recovery||[]).filter((id:string)=>(e.Checks||[]).some((c:any)=>c.ID===id));
 });
}
async function obsSave(){
 obsSync();
 const {Revision,Connections,Environments}=structuredClone(obsDraft);
 for(const env of Environments)for(const check of env.Checks){
  const conn=Connections.find((c:any)=>c.ID===check.Connection);
  if(conn?.Kind!=='grafana'||check.Kind==='change')continue;
  const uid=check.Datasource?.trim();
  if(!uid)continue;
  const sources=conn.Grafana.Datasources??=[];
  if(!sources.some((d:any)=>d.UID===uid))sources.push({UID:uid,Name:uid,Type:check.Kind==='log'?'loki':'prometheus'})
 }
 await api().SaveObservability(obsProjectPath,{Revision,Connections,Environments});
 await done('排查规则已保存');
}
function obsRender(){
 const envs=obsDraft.Environments.map((e:any,i:number)=>obsEnvCard(e,i)).join('');
 modal('排查规则','<div class="actions">'+button('＋ 环境',obsAddEnv)+'</div>'+
  (envs||'<p>还没有环境。</p>')+
  '<div class="actions">'+button('保存排查规则',obsSave,'primary')+'</div>');
 dialog().classList.add('wide');pruneActions();
 document.querySelectorAll<HTMLInputElement>('input[data-obs-conn]').forEach(sel=>{sel.onchange=()=>{obsSync();obsRender()}});
}
function showIncident(v:any,release?:any){
 const label:any={healthy:'健康',degraded:'异常',unknown:'证据不足',recovered:'已恢复'};
 const findings=(v.Findings||[]).map((f:any)=>'<div class="card"><div class="row"><h3>'+esc(f.Title)+'</h3><span class="pill">'+esc(f.Severity)+' · '+esc(f.Status)+'</span></div><p>'+esc(f.Reason||'')+'</p><small>当前 '+esc(f.Value||'-')+(f.Baseline?' · 基线 '+esc(f.Baseline):'')+'</small></div>').join('');
 const evidence=(v.Evidence||[]).map((e:any)=>{
  const sig=(e.Signatures||[]).map((s:any)=>s.Count+'× '+s.Pattern+'\n  例 '+s.Sample).join('\n');
  const text=['状态 '+e.Status+'　样本 '+e.Samples+'　值 '+e.Value,e.Baseline?'相邻窗口基线 '+e.Baseline:'',e.From+' → '+e.To,'查询 '+e.Query,e.Preview?'样例:\n'+e.Preview:'',sig?'日志签名:\n'+sig:'',(e.Issues||[]).join('\n')].filter(Boolean).join('\n');
  return '<details><summary>'+esc(e.Kind)+' · '+esc(e.Title)+' · '+esc(e.Status)+'</summary>'+pre(text)+'</details>';
 }).join('');
 const timeline=(v.Timeline||[]).map((c:any)=>c.At+'　'+c.Kind+'　'+c.Title).join('\n');
 const prompt=(release?'关联部署 '+release.ID+' · '+(release.Image||'')+' '+(release.SourceRun||'')+'。':'')+(v.Question?v.Question+'。':'')+'排查 '+v.Environment+' 的运行异常（结论 '+v.Verdict+'）。发现：'+((v.Findings||[]).map((f:any)=>f.Title).join('；')||'无')+'。证据记录 '+v.ID+'。请先复核证据，再定位代码或给出处置建议。';
 modal('排查 · '+v.Environment,
  '<div class="row"><h2>'+esc(label[v.Verdict]||v.Verdict)+'</h2><span class="pill">'+esc(v.WindowMinutes)+' 分钟窗口</span></div><p>'+esc(v.Summary)+'</p>'+
  (v.Question?pre(v.Question):'')+(v.Analysis?'<h3>模型分析</h3>'+pre(v.Analysis):'')+
  '<h3>发现</h3>'+(findings||'<p>无</p>')+
  '<h3>证据</h3>'+(evidence||'<p>无</p>')+
  '<h3>变更时间线</h3>'+pre(timeline||'无')+
  '<h3>下一步</h3>'+pre((v.NextChecks||[]).join('\n')||'无')+
  '<small>点击分析会将问题、查询结果、日志节选和本地发布摘要发送给默认模型，请先检查敏感内容。</small>'+
  '<div class="actions">'+button(v.Analysis?'重新分析':'分析证据',async()=>{
   const analyzed=await api().AnalyzeIncident(project.Path,v.ID);
   Object.assign(v,analyzed);showIncident(v,release)
  })+button('转为修复任务',async()=>{await startTask(prompt,v.ID)})+'</div>');
}
async function releasePreview(env:string,source='',kind='发布'){const projectPath=project?.Path;
 const p=await api().Platform(projectPath),releases=await api().Releases(projectPath),target=(p.Environments||[]).find((e:any)=>e.Name===env);
 const images=[...new Set<string>([...(target?.Images||[]),...releases.filter((r:any)=>r.Environment===env).flatMap((r:any)=>[r.Image,r.PreviousImage]).filter(Boolean)])];
 modal('部署 · '+env,'<p>使用此环境保存的 Kubernetes 连接和 YAML，选择本次镜像后预览部署。</p><label for="kind_btn">操作</label>'+picker('kind',[['发布','发布'],['回退','回退']],kind)+field('目标镜像（新镜像含 @sha256:…；留空沿用 YAML，回退自动选择）','image','')+'<datalist id="imageOptions">'+images.map(x=>'<option value="'+esc(x)+'">').join('')+'</datalist><details'+(source?' open':'')+'><summary>来源追溯（可选）</summary>'+field('来源 CI 运行','source',source)+'</details><div class="actions">'+button('预览部署',async()=>releaseApproval(await api().PrepareRelease(projectPath,env,val('kind'),val('kind')==='回退'?'':val('source'),val('image'))),'primary')+'</div>');el('image').setAttribute('list','imageOptions');
}

function releaseActions(r:any){
 const env=r.Environment;
 let actions=r.SourceRun?button('来源构建',()=>inspectBuild(r.SourceRun)):'';
 if(r.State!=='待授权'){
  actions+=button('运行排查',async()=>{
   const o=await api().Observability(project.Path);
   if(!o.Environments?.some((e:any)=>e.Name===env&&e.Checks?.length)){
    if(o.Connections?.length)return smartInvestigation(o,r);
    modal('运行排查',pre(env+' 尚未配置观测连接。')+button('观测配置',()=>observabilitySettings(o)));return
   }
   showIncident(await api().Investigate(project.Path,env),r)
  })+button('预览回退',()=>releasePreview(env,'','回退'))
 }
 return '<div class="actions">'+actions+'</div>'
}
async function verifyDeployment(id:string){
 const result=await api().VerifyRelease(id);
 const loading=render(),stamp=viewIdentity(),epoch=dialogEpoch;
 await loading;
 if(viewIdentity()!==stamp||dialogEpoch!==epoch)return;
 modal('核对结果',pre([result.Environment,result.State,result.Problem,result.Image,...(result.Resources||[]).map((x:any)=>[x.Resource,x.State,x.Problem].filter(Boolean).join(' · '))].filter(Boolean).join('\n'))+releaseActions(result))
}
function releaseApproval(r:any){
 const lines=[
  '环境     '+r.Environment,
  'Context 命名空间 '+(r.ContextNamespace||'default'),
  ...(r.Targets?.length?r.Targets.map((t:any)=>'工作负载 '+t.Namespace+'/'+t.Name+' · '+t.Container):['工作负载 '+r.Namespace+'/'+r.Workload+' · '+r.Container]),
  '方式     '+r.Mode,
  (r.Cluster||r.KubeContext)?'集群     '+(r.Cluster||'')+(r.KubeContext?' · '+r.KubeContext:''):'',
  '当前     '+(r.PreviousImage||r.Previous||'未知'),
  '目标     '+(r.Image||r.Digest),
  r.ManifestCommit?'清单提交 '+r.ManifestCommit:'',
  r.SourceRun?'来源构建 '+r.SourceRun:'',
  r.SourceSHA?'来源提交 '+r.SourceSHA:'',
  '有效至   '+fmtTime(r.Expires)
 ].filter(Boolean);
 modal('审批 · '+r.Kind,pre(lines.join('\n'))+button('确认执行'+r.Kind,async()=>{await api().ApproveRelease(r.ID);page='deploy';const loading=done('已执行，等待核对集群状态'),stamp=viewIdentity();await loading;if(viewIdentity()!==stamp||dialog().open)return;modal('部署已提交',pre(r.Environment+' · '+r.Kind)+button('核对集群状态',()=>verifyDeployment(r.ID),'primary'))},'primary'))
}
async function start(){
 dialog().addEventListener('cancel',()=>{dialogEpoch++});
 dialog().addEventListener('close',()=>{if(pendingRefresh&&!dialog().open)taskChanged()});
 window.runtime?.EventsOn('task:changed',taskChanged);
 await resolveRepos();await render()
}
start().catch(report)
