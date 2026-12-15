// A connection string is pasted into the app, never navigated to or logged.
export function parseConnectionString(text: string) {
  if (!text.startsWith('td:')) return;
  const fields = new URLSearchParams(text.slice(3));
  const address = fields.get('hub');
  const send = fields.get('send');
  const read = fields.get('read') ?? undefined;
  if (!address || !send || fields.size !== 2 + Number(!!read)) return;
  if (!URL.canParse(address)) return;
  const url = new URL(address);
  if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password ||
      url.pathname !== '/' || url.search || url.hash) return;
  return { address: url.origin, send, read };
}
