import {test, expect} from 'bun:test';
import vm from 'node:vm';
import {bundleApp} from './test_bundle';

test('Agent settings edit, diagnostics and defaults use the same workbench registry', async () => {
  const nodes = new Map<string, any>();
  const node = (id: string) => {
    if (!nodes.has(id)) nodes.set(id, {
      value: '', innerHTML: '', open:false, style:{}, dataset:{}, classList:{add(){},remove(){},toggle(){}},
      addEventListener(){}, setAttribute(){}, querySelectorAll:()=>[], focus(){},
      insertAdjacentHTML(where:string,html:string){expect(where).toBe('beforeend');this.innerHTML+=html;},
      querySelector:()=>({insertAdjacentHTML: (_where:string,html:string)=>{node(id).innerHTML+=html;}}),
      showModal(){this.open=true;}, close(){this.open=false;},
    });
    return nodes.get(id);
  };
  const document = {getElementById:node, querySelectorAll:()=>[], querySelector:()=>null, addEventListener(){}};
  const storage = new Map([['projects','["A"]'],['activeProject','A']]);
  const agents:any[] = [{ID:'claude',Name:'Claude Code',Disabled:true}];
  const config = {Agents:agents,Default:'builtin',Revision:'1'};
  const app = {
    ClientVersion:async()=> '1.2.3 (42)',
    Models:async()=>[], Settings:async()=>({}), ModelProviders:async()=>[],
    Project:async()=>({Path:'A'}), TaskSummaries:async()=>({Items:[] as {ID:string}[]}),
    AgentSettings:async()=>({Config:config,Paths:{}}), ACPAgents:async()=>config,
    ACPInfo:async()=>({Version:'demo'}),
    TestAgent:async(a:any)=>({Models:['demo-1'],Version:a.Name}),
    SaveAgent:async(rev:string,a:any)=>{expect(rev).toBe('1');if(a.ID) Object.assign(agents[0],a); else agents.push({...a,ID:'acp:test'});},
    SetDefaultAgent:async(_rev:string,id:string)=>{config.Default=id;},
  };
  const context:any = {
    document, window:{go:{main:{App:app}},runtime:{EventsOn(){}}},
    localStorage:{getItem:(k:string)=>storage.get(k)||null,setItem:(k:string,v:string)=>storage.set(k,v)},
    requestAnimationFrame:(fn:()=>void)=>fn(),setTimeout,clearTimeout,console
  };
  vm.runInNewContext(await bundleApp(),context);
  await new Promise(r=>setTimeout(r,0));
  const h=context.harness;
  expect(h.expandCommand('/review changes').mode).toBe('read');
  expect(h.expandCommand('/plan refactor').mode).toBe('plan');
  expect(h.mentions('读 @src/a @src/a @"a b" @.env',['src/a','a b'])).toEqual(['src/a','a b']);
  async function click(id:string,label:string) {
    const match=[...node(id).innerHTML.matchAll(/data-act="(\d+)"[^>]*>([^<]+)<\/button>/g)].find(m=>m[2]===label);
    expect(match).toBeDefined();
    await h.actions.get(match![1])();
  }
  await h.openPage(0,'settings');
  const version = '<small class="settingsVersion">客户端版本 1.2.3 (42)</small>';
  expect(node('view').innerHTML.endsWith(version)).toBe(true);
  await click('view','Coding Agents');
  expect(node('view').innerHTML.endsWith(version)).toBe(true);
  await click('view','添加 ACP Agent');
  node('agentName').value='Demo';
  node('agentPath').value='/opt/test';
  node('agentArgs').value='--profile\nexample value';
  await click('dialogBody','测试连接并获取模型');
  await click('agentModels','demo-1');
  await click('dialogBody','保存');
  expect(agents[1].Args).toEqual(['--profile','example value']);
  expect(agents[1].Model).toBe('demo-1');
  await click('view','设为默认');
  await h.openPage(0,'tasks');
  expect(node('view').innerHTML).toContain('id="chatAgent" value="acp:test"');
  expect(node('view').innerHTML).not.toContain('Claude Code');
  expect(node('agentOptions').innerHTML).toContain('value="demo-1"');

  await h.openPage(0,'settings');
  await click('view','启用');
  expect(agents[0].Disabled).toBe(false);
  app.TaskSummaries = async()=>({Items:[{ID:'prior'}]});
  Object.assign(app,{TaskView: async()=>({ID:'prior', Project:'A', AgentID:'builtin', Status:'完成', Messages:[], Config:{}})});
  await h.openPage(0,'tasks');
  expect(h.state().activeChat).toBe('prior');
  expect(node('view').innerHTML).toContain('Claude Code · 新对话');
  node('chatAgent').value='claude';
  await node('chatAgent').onchange();
  expect(h.state().activeChat).toBe('');
  expect(node('view').innerHTML).toContain('id="chatAgent" value="claude"');
  expect(config.Default).toBe('acp:test');
  expect(node('view').innerHTML).toContain('带入上个会话摘要');
});
