import { api, dialog } from '../../api/client';
import { button, modal } from '../../components/dialog';
import { el, esc, pre } from '../../components/ui';
import { session } from '../../state/view';

const commands: Record<string,[string,string]> = {
  review:['只读审查当前改动','请审查当前代码变更，按严重程度列出问题及文件位置，不修改文件。'],
  plan:['只读制定方案','请调查项目，列出实施计划、风险和验收步骤。'],
  fix:['修复问题','请定位并修复以下问题，运行相关验证。'],
  test:['验证项目','请根据项目开发规范执行相关测试，报告结果及失败原因。'],
  diff:['查看工作区变更',''],
  compact:['压缩已有对话',''],
  init:['起草项目规范','分析项目，给出 AGENTS.md 草稿，不直接写入文件。'],
  build:['查询构建','查询本项目最近构建，使用 latest_failure 分析失败日志，核对提交与源码。'],
  logs:['排查日志','检查本项目已有运维排查证据，结合源码分析原因，明确证据和待验证项。'],
  skill:['使用已启用的 Skill','请使用项目已启用的 Skill 处理任务。'],
};
export function expandCommand(text:string) {
  const m=text.match(/^\/(\w+)(?:\s|$)/);
  const key=m?.[1] || '';
  if (!Object.hasOwn(commands,key)) return {goal:text,mode:'',key:''};
  const mode=key==='plan'?'plan':['review','init','build','logs'].includes(key)?'read':'';
  return {key, mode, goal:[commands[key]![1],text.slice(m![0].length).trim()].filter(Boolean).join('\n')};
}
export function mentions(text:string,files:string[]):string[]{
  return [...new Set(Array.from(text.matchAll(/(?:^|\s)@(?:"([^"]+)"|([^\s]+))/g),m=>m[1]||m[2]||'').filter(p=>files.includes(p)))].slice(0,8);
}
export async function changes(project:string){
  const paths:string[]=await api().WorkspaceChanges(project);
  modal('工作区变更 · '+paths.length,'<p>当前项目相对 HEAD 的全部变更，包含手工修改及其他会话。</p>'+
    (paths.length?'<div class="actions">'+paths.map(path=>button(path,async()=>{
      const patch=await api().WorkspacePatch(project,path);
      modal(path,button('返回文件列表',()=>changes(project))+pre(patch));
      dialog().classList.add('wide');
    },'fileChip')).join('')+'</div>':'<p>工作区干净</p>'));
}
export function bindShortcuts(g:HTMLTextAreaElement,builtin:boolean){
  const list=el('chatSuggestions');
  if(!list)return;
  const hide=()=>{list.hidden=true;list.innerHTML='';};
  const update=()=>{
    const before=g.value.slice(0,g.selectionStart);
    const m=before.match(/(?:^|\s)(@[^\s]*|^\/\w*)$/);
    if(!m)return hide();
    const token=m[1]!, needle=token.slice(1).toLowerCase();
    const choices:string[] = token.startsWith('@')
      ? (session.project.Files||[]).filter((p:string)=>p.toLowerCase().includes(needle)&&!/[\n"]/.test(p)).slice(0,8)
      : Object.keys(commands).filter(k=>(builtin||k==='diff')&&k.startsWith(needle));
    const start=before.length-token.length;
    list.innerHTML=choices.map((s,i)=>'<button type="button" data-index="'+i+'">'+esc(token[0]==='@'?s:'/'+s+' · '+commands[s]![0])+'</button>').join('');
    list.hidden=!choices.length;
    list.onclick=(event)=>{
      const b=(event.target as Element).closest('button');if(!b)return;
      const choice=choices[Number(b.dataset.index)]!;
      g.setRangeText(token[0]==='@'?'@'+(/\s/.test(choice)?'"'+choice+'"':choice)+' ':'/'+choice+' ',start,before.length,'end');
      g.dispatchEvent(new Event('input',{bubbles:true}));g.focus();hide();
    };
  };
  g.addEventListener('input',update);
  g.addEventListener('keydown',e=>{if(e.key==='Escape')hide()});
  g.addEventListener('blur',()=>setTimeout(hide,160));
}
