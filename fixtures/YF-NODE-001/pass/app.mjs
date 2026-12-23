import { execFile } from 'node:child_process';
export function run() {
  execFile('ls', ['-l'], () => {});
  return Buffer.alloc(10);
}
