import { exec } from 'child_process';
export function run(input) {
  exec(input);
  const b = Buffer.allocUnsafe(10);
  return b;
}
