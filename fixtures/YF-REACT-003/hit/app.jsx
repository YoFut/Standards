export function C(props) {
  const [x, setX] = useState(0);
  useEffect(() => { setX(props.v); }, []);
  return <ul>{items.map((it, index) => <li key={index}>{it}</li>)}</ul>;
}
