import { expect, test } from 'bun:test';
import { md } from '../src/pages/chat/render';

test('renders Codex tables, task lists and nested formatting', () => {
  const html = md('## 结果\n\n| 服务 | 状态 |\n| --- | --- |\n| api | **正常** |\n\n- [x] 构建\n  - `go test`');
  expect(html).toContain('<h2>结果</h2>');
  expect(html).toContain('<div class="tableScroll"><table>');
  expect(html).toContain('<td><strong>正常</strong></td>');
  expect(html).toContain('type="checkbox"');
  expect(html.match(/<ul>/g)).toHaveLength(2);
  expect(html).toContain('<code>go test</code>');
});

test('a streamed code fence renders before its closing delimiter', () => {
  const partial = '```html\n<div>hello</div>';
  expect(md(partial)).toContain('<span class="codeLang">html</span><code>&lt;div&gt;hello&lt;/div&gt;</code>');
  expect(md(partial)).toBe(md(partial + '\n```'));
});

test('desktop replies do not execute HTML, embed images or open arbitrary protocols', () => {
  const html = md('<script>alert(1)</script>\n\n<pre><img src=x></pre>\n\n![alt](https://example.com/img) [bad](javascript:alert(1)) [docs](https://example.com) [go](/repo/main.go:12)');
  expect(html).not.toMatch(/<script|<img|javascript:/i);
  expect(html).toContain('href="https://example.com"');
  expect(html).toContain('title="/repo/main.go:12"');
});
