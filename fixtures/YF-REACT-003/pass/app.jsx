export function C() {
  useEffect(() => { fetchData().then(load); }, []);
  return <ul>{items.map((it) => <li key={it.id}>{it}</li>)}</ul>;
}
