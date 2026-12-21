export function C() {
  useEffect(() => { doWork(); return () => cleanup(); }, [x]);
  return null;
}
