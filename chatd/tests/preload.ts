import { afterAll } from 'bun:test';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const runDirectory = mkdtempSync(join(tmpdir(), 'bun-'));
process.env.TMPDIR = runDirectory;

afterAll(() => rmSync(runDirectory, { recursive: true, force: true }));
