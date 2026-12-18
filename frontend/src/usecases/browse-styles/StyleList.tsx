import { useEffect, useMemo, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Group, Stack, Text } from '@mantine/core';
import { appInfo } from '../../features/application/queries';
import { stylePreview, subscribePreview } from '../../features/display/queries';
import { useSettingsDraft } from '../configure-hub/SettingsDraft';
import { compiledStyles, loadStyleCatalog, type StyleDefinition } from '../../features/styles/catalog';
import { DeleteStyle } from '../delete-style/DeleteStyle';
import { ErrorNotice } from '../../shared/ErrorNotice';

const legacyBuiltins: (StyleDefinition & { builtin: boolean })[] = [
  { id: 'gauges', name: 'Gauges', builtin: true },
  { id: 'bars', name: 'Bars', builtin: true },
];
const compiled = compiledStyles();
const builtinIds = new Set(compiled.map(style => style.id));

function styleCards(catalog: StyleDefinition[], presentation: boolean) {
  const order = (a: StyleDefinition, b: StyleDefinition) => a.name < b.name ? -1 : a.name > b.name ? 1 : a.id < b.id ? -1 : a.id > b.id ? 1 : 0;
  const builtins = presentation ? [...legacyBuiltins, ...compiled.filter(style => !legacyBuiltins.some(legacy => legacy.id === style.id)).sort(order).map(style => ({ ...style, builtin: true }))] : legacyBuiltins;
  const extras = catalog.filter(style => !builtinIds.has(style.id))
    .sort(order)
    .map(style => ({ ...style, builtin: false }));
  return [...builtins, ...extras];
}

export function StyleList({ disabled }: { disabled: boolean }) {
  const draft = useSettingsDraft();
  const { data: info } = useQuery(appInfo());
  const catalog = useQuery({
    queryKey: ['styles', 'catalog'],
    queryFn: loadStyleCatalog,
  });
  const presentation = draft?.saved.presentation != null;
  const cards = useMemo(() => styleCards(catalog.data ?? [], presentation), [catalog.data, presentation]);
  const [revision, setRevision] = useState(0);
  const [images, setImages] = useState<Record<string, string>>({});
  const [failures, setFailures] = useState<Record<string, string>>({});
  const mountedRef = useRef(true);
  const runningRef = useRef(false);
  const pendingRef = useRef(false);
  const cardsRef = useRef(cards);
  cardsRef.current = cards;
  useEffect(() => {
    mountedRef.current = true;
    return () => { mountedRef.current = false; };
  }, []);
  useEffect(() => subscribePreview(() => setRevision(value => value + 1)), []);
  useEffect(() => {
    const run = async () => {
      if (runningRef.current) {
        pendingRef.current = true;
        return;
      }
      runningRef.current = true;
      try {
        do {
          pendingRef.current = false;
          const current = cardsRef.current;
          const results = await Promise.all(current.filter(card => !card.unavailable).map(async (card): Promise<{ id: string; url?: string; error?: string }> => {
            try {
              return { id: card.id, url: await stylePreview(card.id) };
            } catch (error) {
              return { id: card.id, error: error instanceof Error ? error.message : String(error) };
            }
          }));
          if (!mountedRef.current) return;
          setImages(prev => {
            const next = { ...prev };
            for (const item of results) {
              if (item.url !== undefined) next[item.id] = item.url;
              else delete next[item.id];
            }
            return next;
          });
          setFailures(prev => {
            const next = { ...prev };
            for (const item of results) {
              if (item.error !== undefined) next[item.id] = item.error;
              else delete next[item.id];
            }
            return next;
          });
        } while (pendingRef.current && mountedRef.current);
      } finally {
        runningRef.current = false;
      }
    };
    void run();
  }, [cards, revision]);
  if (!draft) return null;
  const compatible = new Set(draft.saved.compatibleThemeIDs);
  const themed = !!draft.saved.themes?.length;
  const canUse = (card: StyleDefinition) => !card.unavailable && (!themed || compatible.has(card.id));
  const selectedID = themed ? draft.style : draft.style.toLowerCase();
  const tile = (card: StyleDefinition & { builtin: boolean }) => {
    const selected = card.id === selectedID;
    const name = info?.uiMock && card.builtin ? card.name.replace(' 3.5"', '') : card.name;
    return <article key={card.id} aria-label={name}>
      <button type="button" className="choose" aria-label={name} aria-pressed={selected}
        disabled={!canUse(card) || draft.saving || disabled}
        onClick={() => !selected && draft.setStyle(themed ? card.id : card.name)}>
        <span className="thumb">
          {card.unavailable ? 'Style unavailable' : images[card.id]
            ? <img src={images[card.id]} alt={name+' preview'}/>
            : failures[card.id] ?? 'No image yet.'}
        </span>
        <strong>{name}</strong>
        <small><span>{card.builtin ? 'Built-in' : 'Custom'}</span>{selected && <b>In use</b>}</small>
      </button>
      {!card.builtin && <DeleteStyle style={card} active={selected}/>}
    </article>;
  }
  const errors = <>
    <ErrorNotice error={catalog.error}/>
    {draft.fields.limitStyle && <Text c="red">{draft.fields.limitStyle}</Text>}
  </>;
  if (info?.uiMock) {
    const sizes = new Map(draft.saved.themes?.map(theme => [theme.id, Math.max(theme.width, theme.height)]));
    const devices = [
      { name: 'TURZX 3.5-inch', styles: cards.filter(card => sizes.get(card.id) === 480) },
      { name: 'TURZX 9.2-inch', styles: cards.filter(card => sizes.get(card.id) === 1920) },
    ];
    const current = devices.filter(device => device.styles.some(canUse));
    const unavailable = cards.filter(card => !sizes.has(card.id));
    return <Stack gap="md">
      {errors}
      {current.map(({ name, styles }) => <Stack key={name} gap="xs">
        <Group justify="space-between" gap="xs">
          <Text component="h4" size="sm" fw={600}>{name} ({styles.length})</Text>
          {current.length === 1 && <Text size="xs" fw={600} c="var(--dashboard-mint)">Current device</Text>}
        </Group>
        <div className="tiles" role="group" aria-label={name}>{styles.map(tile)}</div>
      </Stack>)}
      {devices.filter(device => !current.includes(device)).map(({ name, styles }) =>
        <details key={name} className="device-styles">
          <summary>{name} ({styles.length})</summary>
          <div className="tiles" role="group" aria-label={name}>{styles.map(tile)}</div>
        </details>)}
      {unavailable.length > 0 && <div className="tiles">{unavailable.map(tile)}</div>}
    </Stack>;
  }
  const available = cards.filter(canUse);
  const other = cards.filter(card => !canUse(card));
  return <Stack gap="md">
    {errors}
    {available.length ? <div className="tiles" aria-label="Compatible styles" role="group">{available.map(tile)}</div> : <Text>No compatible styles</Text>}
    {other.length > 0 && <details open>
      <summary style={{ cursor: 'pointer', marginBottom: 12 }}>Other styles ({other.length})</summary>
      <div className="tiles">{other.map(tile)}</div>
    </details>}
  </Stack>;
}
