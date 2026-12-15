// Ambient declarations for Web/Node runtime globals used by the SDK that are
// not included in the `ES2022` lib (no `dom` or `@types/node` in tsconfig).
// These exist at runtime in Node 20+.

declare function fetch(input: string, init?: RequestInit): Promise<Response>;

declare interface RequestInit {
  method?: string;
  headers?: Record<string, string> | null;
  body?: string | null;
}

declare class Response {
  constructor(body?: unknown, init?: Record<string, unknown>);
  readonly ok: boolean;
  readonly status: number;
  readonly statusText: string;
  readonly headers: Headers;
  json(): Promise<unknown>;
}

declare class Headers {
  get(name: string): string | null;
}

declare function setTimeout(handler: () => void, ms?: number): void;

declare class URLSearchParams {
  constructor(init?: string | Record<string, string> | string[][]);
  append(name: string, value: string): void;
  toString(): string;
}

