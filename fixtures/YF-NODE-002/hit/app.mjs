import fs from 'node:fs';
export function read(req) {
  return fs.readFileSync(req.path, 'utf8');
}
