export function run(code) {
  eval(code);
  setTimeout('run()', 10);
}
