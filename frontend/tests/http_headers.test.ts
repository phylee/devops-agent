import { expect, test } from 'bun:test';
import { initialHeaders, collectHeaders } from '../src/components/http_headers';

test('old HTTP credentials keep the original scheme when edited', () => {
  expect(initialHeaders({ Token: 'token', Headers: '{"X-Key":"k"}' })).toEqual({
    Authorization: 'Bearer token',
    'X-Key': 'k',
  });
  expect(initialHeaders({ Kind: 'elasticsearch', Token: 'val' })).toEqual({ Authorization: 'ApiKey val' });
  expect(initialHeaders({ Kind: 'elasticsearch', Token: 'user:pass', Elastic: { Auth: 'basic' } })).toEqual({
    Authorization: 'Basic dXNlcjpwYXNz',
  });
  expect(initialHeaders({ Kind: 'elasticsearch', Token: 'val', Elastic: { Auth: 'none' } })).toEqual({});
  expect(initialHeaders({ Token: '', Headers: { 'X-Key': 'saved' } })).toEqual({ 'X-Key': 'saved' });
});
test('headers are single-valued and blank rows are ignored', () => {
  expect(
    collectHeaders([
      ['', ''],
      [' X-Tenant-ID ', ' team '],
    ])
  ).toEqual({ 'X-Tenant-ID': 'team' });
  expect(() =>
    collectHeaders([
      ['X-Token', 'one'],
      ['x-token', 'two'],
    ])
  ).toThrow();
  expect(() => collectHeaders([['bad name', 'x']])).toThrow();
  expect(() => collectHeaders([['Authorization', '']])).toThrow();
});
