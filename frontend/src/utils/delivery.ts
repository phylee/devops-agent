export type BuildSource = { URL: string; Branch: string; SHA: string };
export type BuildDraft = { source: BuildSource; evidence: string };
type Log = { Name: string; Text?: string; Problem?: string };

// Reserve space for every job so an early verbose job cannot hide the failure.
export function evidenceText(failures: string[], logs: Log[]) {
  const summary = failures.join('\n').slice(0, 2000);
  const jobs = logs.slice(0, 20);
  const limit = Math.floor(12000 / Math.max(1, jobs.length));
  const excerpts = jobs.map((job) => {
    const text = job.Text || job.Problem || '';
    const tail = text.length > limit ? '…' + text.slice(-limit).replace(/^[\uDC00-\uDFFF]/, '') : text;
    return '[' + job.Name.slice(0, 80) + ']\n' + tail;
  });
  return [summary, ...excerpts].filter(Boolean).join('\n');
}

export function deploymentTargets(envs: any[] = []) {
  return (envs || []).filter((e) => e.Namespace || e.Workload || e.Container || e.Manifests?.length);
}
