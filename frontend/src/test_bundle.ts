// Exercise the same module graph as the desktop bundle, exposing test hooks only in the VM.
export async function bundleApp(hooks:string){
 const result=await Bun.build({
  entrypoints:[import.meta.dir+'/app.ts'],target:'browser',format:'iife',
  plugins:[{name:'vm-harness',setup(build){
   build.onLoad({filter:/\/app\.ts$/},async ({path})=>({
    loader:'ts',contents:await Bun.file(path).text()+'\nglobalThis.harness='+hooks+';'
   }))
  }}]
 });
 if(!result.success)throw new AggregateError(result.logs);
 return result.outputs[0].text()
}
