import {test,expect} from 'bun:test';
import vm from 'node:vm';
import {readFileSync} from 'node:fs';
function deferred<T>(){let resolve!:(v:T)=>void;const promise=new Promise<T>(r=>resolve=r);return {promise,resolve}}
const tick=()=>new Promise(r=>setTimeout(r,0));

test('actual page loaders, send and deployment preview discard old project work',async()=>{
 const nodes=new Map<string,any>();
 const node=(id:string)=>{if(!nodes.has(id))nodes.set(id,{innerHTML:'',value:'',style:{},hidden:false,open:false,scrollHeight:100,scrollTop:0,clientHeight:100,dataset:{},classList:{add(){},remove(){},toggle(){}},addEventListener(){},setAttribute(){},querySelectorAll:()=>[],focus(){},dispatchEvent(){},showModal(){this.open=true},close(){this.open=false}});return nodes.get(id)};
 const document={getElementById:(id:string)=>id==='goal'&&!node('view').innerHTML.includes('id="goal"')?null:node(id),querySelectorAll:()=>[],querySelector:()=>null,addEventListener(){}};
 let slowTasks:ReturnType<typeof deferred<any>>|null=null,slowPlatform:ReturnType<typeof deferred<any>>|null=null;
 const created=deferred<string>(),createRequests:any[]=[];
 const api={Project:async(path:string)=>({Path:path}),TaskSummaries:(path:string)=>path==='A'&&slowTasks?slowTasks.promise:Promise.resolve({Items:[],HasMore:false}),Platform:(path:string)=>path==='A'&&slowPlatform?slowPlatform.promise:Promise.resolve({Repository:path,Environments:[]}),Releases:async()=>[],Create:(r:any)=>{createRequests.push(r);return created.promise}};
 const storage=new Map([['projects','["A","B"]'],['activeProject','A']]);
 const context:any={document,window:{go:{main:{App:api}},runtime:{EventsOn(){}}},localStorage:{getItem:(k:string)=>storage.get(k)||null,setItem:(k:string,v:string)=>storage.set(k,v),removeItem:(k:string)=>storage.delete(k)},setTimeout,clearTimeout,requestAnimationFrame:(fn:()=>void)=>fn(),Event:class{},console};
 let scope=readFileSync(new URL('./view_scope.ts',import.meta.url),'utf8').replace(/export /g,'');
 let app=readFileSync(new URL('./app.ts',import.meta.url),'utf8').replace(/^import .*\n/,'').replace('export {};','');
 app+='\n globalThis.harness={openPage,sendTask,releasePreview,state:()=>({path:project?.Path,activeChat})};';
 const source=new Bun.Transpiler({loader:'ts'}).transformSync(scope+'\n'+app);
 vm.runInNewContext(source,context);await tick();await tick();
 const h=context.harness;
 slowTasks=deferred();const stale=h.openPage(0,'tasks').catch((e:any)=>e);await tick();
 await h.openPage(1,'deploy');expect(node('view').innerHTML).toContain('部署');
 slowTasks.resolve({Items:[{ID:'old-task'}],HasMore:false});const error=await stale;expect(error.constructor.name).toBe('StaleViewError');expect(h.state().path).toBe('B');expect(node('view').innerHTML).toContain('部署');
 slowTasks=null;await h.openPage(0,'tasks');node('goal').value='fix A';
 const sending=h.sendTask();await tick();await h.openPage(1,'tasks');created.resolve('created-for-A');await sending;
 expect(createRequests[0].Project).toBe('A');expect(h.state()).toEqual({path:'B',activeChat:''});
 await h.openPage(0,'deploy');slowPlatform=deferred();const preview=h.releasePreview('prod').catch((e:any)=>e);await tick();await h.openPage(1,'tasks');
 slowPlatform.resolve({Environments:[]});expect((await preview).constructor.name).toBe('StaleViewError');expect(node('dialog').open).toBe(false);
});
