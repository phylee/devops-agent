export class StaleViewError extends Error {
  constructor() {
    super('页面已切换，忽略过期结果');
  }
}

// Check both success and failure responses before any caller can mutate UI state.
export function scopedClient<T extends object>(client: T, identity: () => string): T {
  return new Proxy(client, {
    get(target, key) {
      const method = Reflect.get(target, key);
      if (typeof method !== 'function') return method;
      return (...args: unknown[]) => {
        const stamp = identity();
        const check = () => {
          if (identity() !== stamp) throw new StaleViewError();
        };
        return Promise.resolve()
          .then(() => {
            check();
            return method.apply(target, args);
          })
          .then(
            (value) => {
              check();
              return value;
            },
            (error) => {
              check();
              throw error;
            }
          );
      };
    },
  });
}
