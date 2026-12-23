export function C(props) {
  props.name = 'x';
  return <div dangerouslySetInnerHTML={{ __html: 'x' }} />;
}
