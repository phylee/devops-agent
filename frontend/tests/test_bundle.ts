export async function bundleApp() {
  const result = await Bun.build({
    entrypoints: [import.meta.dir + '/harness.ts'],
    target: 'browser',
    format: 'iife',
  });
  if (!result.success) throw new AggregateError(result.logs);
  return result.outputs[0].text();
}
