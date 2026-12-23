import fs from 'node:fs';
export function read(req) {
  return fs.readFile(req.path, 'utf8', () => {});
}
