import {test,expect} from 'bun:test';
import vm from 'node:vm';
import {readFileSync} from 'node:fs';
const tick=()=>new Promise(r=>setTimeout(r,0));

// 选中 Jenkins 后表单只保留 Jenkins 字段，保存时提交的平台是 jenkins。
test('CI connection switches to Jenkins and saves the Jenkins fields',async()=>{
  const nodes=new Map<string,any>();
  const node=(id:string)=>{if(!nodes.has(id))nodes.set(id,{innerHTML:'',value:'',style:{},hidden:false,open:false,scrollHeight:100,scrollTop:0,clientHeight:100,dataset:{},classList:{add(){},remove(){},toggle(){}},addEventListener(){},setAttribute(){},querySelectorAll:()=>[],focus(){},dispatchEvent(){},showModal(){this.open=true},close(){this.open=false}});return nodes.get(id)};
  const document={getElementById:(id:string)=>node(id),querySelectorAll:()=>[],querySelector:()=>null,addEventListener(){}};
  let saved:any=null;const triggered:any[]=[];
  const platform:any={Repository:'',GitHubToken:'',CI:{},Environments:[]};
  const api={Project:async(path:string)=>({Path:path}),Platform:async()=>platform,BuildRuns:async()=>[],Releases:async()=>[],TaskSummaries:async()=>({Items:[],HasMore:false}),TriggerBuild:async(...args:any[])=>{triggered.push(args);return ""},SavePlatform:async(_path:string,p:any)=>{saved=p}};
  const storage=new Map([['projects','["A"]'],['activeProject','A']]);
  const context:any={document,window:{go:{main:{App:api}},runtime:{EventsOn(){}}},localStorage:{getItem:(k:string)=>storage.get(k)||null,setItem:(k:string,v:string)=>storage.set(k,v),removeItem:(k:string)=>storage.delete(k)},setTimeout,clearTimeout,requestAnimationFrame:(fn:()=>void)=>fn(),Event:class{},console};
  const scope=readFileSync(new URL('./view_scope.ts',import.meta.url),'utf8').replace(/export /g,'');
  let app=readFileSync(new URL('./app.ts',import.meta.url),'utf8').replace(/^import .*\n/,'').replace('export {};','');
  app+='\n globalThis.harness={platformSettings,actions,openPage,triggerBuildDialog};';
  const source=new Bun.Transpiler({loader:'ts'}).transformSync(scope+'\n'+app);
  vm.runInNewContext(source,context);await tick();await tick();
  const h=context.harness;
  node('ciProvider').value='github'; // 渲染出的隐藏 input 带有初始平台
  await h.platformSettings(platform);
  expect(node('ciProvider').value).toBe('github');
  expect(node('jenkinsCI').hidden).toBe(true);
  expect(node('repoCI').hidden).toBe(false);
  node('ciProvider').value='jenkins';
  node('ciProvider').onchange();
  expect(node('jenkinsCI').hidden).toBe(false);
  expect(node('repoCI').hidden).toBe(true);
  node('jenkinsUrl').value='https://ci.example.com/jenkins';
  node('jenkinsJob').value='team/app';
  node('jenkinsMultibranch').checked=false;
  await h.actions.get([...h.actions.keys()].pop()!)();
  expect(saved.Repository).toBe('');
  expect(saved.GitHubToken).toBe('');
  expect(saved.CI.Provider).toBe('jenkins');
  expect(saved.CI.Workflow).toBe('');
  expect(saved.CI.URL).toBe('https://ci.example.com/jenkins');
  expect(saved.CI.Job).toBe('team/app');
  expect(saved.CI.Multibranch).toBe(false);
  platform.Repository='team/app';platform.CI={Provider:'github',Workflow:'build.yml'};
  await h.openPage(0,'build');
  expect(node('view').innerHTML).toContain('构建历史');
  expect(node('view').innerHTML).not.toContain('查询已有构建');
  expect(node('view').innerHTML).not.toContain('最近构建');
  expect(node('view').innerHTML).not.toContain('buildRef');
  h.triggerBuildDialog('A',platform.CI);
  node('buildRef').value='feature/login';
  const submit=h.actions.get([...h.actions.keys()].pop()!);
  await Promise.all([submit(),submit()]);
  expect(triggered).toEqual([['A','feature/login',{}]]);
  // 触发后只提示成功并关闭弹窗，不再给出“打开 CI 平台”入口；构建历史在关闭后刷新。
  expect(node('dialogBody').innerHTML).toContain('触发成功');
  expect(node('dialogBody').innerHTML).not.toContain('打开 CI 平台');
  expect(node('dialog').open).toBe(false);
  expect(node('buildRuns').innerHTML).toContain('暂无构建记录');
});
