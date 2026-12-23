export function run(fn) {
  fn();
  setTimeout(fn, 10);
}
