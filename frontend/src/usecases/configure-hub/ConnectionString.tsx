import { useState } from 'react';
import { Button, SegmentedControl, TextInput } from '@mantine/core';
import type { Participant } from './connectionGraph';
import styles from './ConnectionCanvas.module.css';

export type Hub = { id: string; uuid: string; name: string; address: string };

function createString(hub: Hub, display: boolean) {
  const fields = new URLSearchParams({ hub: hub.address, id: hub.uuid });
  fields.set('send', 'demo-send-' + crypto.randomUUID());
  if (display) fields.set('read', 'demo-read-' + crypto.randomUUID());
  return 'td-demo:' + fields;
}

export function Invite({ hub, join }: { hub: Hub; join: () => void }) {
  const [display, setDisplay] = useState(true);
  const [result, setResult] = useState<{ text: string; copied: boolean }>();
  async function copy() {
    const text = createString(hub, display);
    try {
      await navigator.clipboard.writeText(text);
      setResult({ text, copied: true });
    } catch {
      setResult({ text, copied: false });
    }
  }
  return <div className={styles.tokens}>
    <h4>Invite a device</h4>
    <small>{hub.address}</small>
    <SegmentedControl fullWidth data={['Upload only', 'Upload & display']} value={display ? 'Upload & display' : 'Upload only'}
      onChange={value => { setDisplay(value === 'Upload & display'); setResult(undefined); }} />
    <small>{display ? 'Upload usage and view Hub totals.' : 'Upload usage only.'}</small>
    <Button disabled={!hub.address.trim()} onClick={copy}>Copy connection string</Button>
    {result && <>
      <small role="status">{result.copied ? 'Copied. Paste on the new device.' : 'Select and copy the sample string manually.'}</small>
      {!result.copied && <TextInput aria-label="Sample connection string" value={result.text} readOnly
        onFocus={event => event.currentTarget.select()} />}
      <Button variant="light" onClick={join}>Try on new device</Button>
    </>}
  </div>;
}

export function parseConnectionString(text: string, hubs: Hub[]) {
  if (!text.startsWith('td-demo:')) return;
  const fields = new URLSearchParams(text.slice(8));
  const hub = hubs.find(item => item.address === fields.get('hub') && item.uuid === fields.get('id'));
  const send = fields.get('send');
  const read = fields.get('read');
  if (!hub || !send || fields.size !== 3 + Number(!!read)) return;
  if (!/^demo-send-[a-f0-9-]{36}$/.test(send)) return;
  if (read && !/^demo-read-[a-f0-9-]{36}$/.test(read)) return;
  return { hub, upload: true, display: !!read };
}

export function Join({ hubs, connect, name }: {
  hubs: Hub[]; connect: (device: Participant) => void; name: string;
}) {
  const [text, setText] = useState('');
  const [nodeName, setNodeName] = useState(name);
  const [error, setError] = useState('');
  const info = parseConnectionString(text.trim(), hubs);
  async function paste() {
    try {
      setText(await navigator.clipboard.readText());
      setError('');
    } catch {
      setText('');
      setError('Paste manually in the field above.');
    }
  }
  return <aside className={styles.inspector} aria-label="Join a Hub">
    <div className={styles.panelHeader}><small>New device</small><h3>{name}</h3></div>
    <div className={styles.fields}>
      <div className={styles.tokens}>
        <h4>Join a Hub</h4>
        <TextInput label="Node name" value={nodeName} placeholder={name} onChange={event => setNodeName(event.currentTarget.value)} />
        <small>Use a sample connection string from a Hub in this diagram.</small>
        <TextInput aria-label="Connection string" type="password" autoComplete="off" placeholder="Connection string"
          value={text} onChange={event => { setText(event.currentTarget.value); setError(''); }}
          error={error || (text && !info ? 'Invalid sample string or unknown Hub.' : undefined)} />
        <Button variant="light" onClick={paste}>Paste connection string</Button>
        {info && <div className={styles.review}>
          <b>{info.hub.name}</b><small>{info.hub.address}</small>
          <span>{info.display ? 'Upload & display' : 'Upload only'}</span>
        </div>}
        <Button disabled={!info} onClick={() => info && connect({ id: crypto.randomUUID(), name: nodeName.trim() || name,
          hub: info.hub.id, upload: info.upload, display: info.display })}>Connect</Button>
      </div>
    </div>
  </aside>;
}
