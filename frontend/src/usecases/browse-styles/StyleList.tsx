import { useEffect, useMemo, useState, type ReactNode } from 'react';
import { focusManager, useQuery } from '@tanstack/react-query';
import { Group, Stack, Text } from '@mantine/core';
import { stylePreview, subscribePreview } from '../../features/display/queries';
import { useSettingsDraft } from '../configure-hub/SettingsDraft';
import { compiledStyles, loadStyleCatalog, type StyleDefinition } from '../../features/styles/catalog';
import { DeleteStyle } from '../delete-style/DeleteStyle';
import { ErrorNotice } from '../../shared/ErrorNotice';

type StyleCard = StyleDefinition & { builtin: boolean };
type Preview = { url?: string; error?: string };
const legacyBuiltins: StyleCard[] = [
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

// Each visible group refreshes independently. Opening a second device should
// request its previews only, and closing it should release the image data.
function StyleTiles({ cards, label, ready, tile }: {
  cards: StyleCard[]; label?: string; ready: boolean;
  tile: (card: StyleCard, preview?: Preview) => ReactNode;
}) {
  const [previews, setPreviews] = useState<Record<string, Preview>>({});
  useEffect(() => {
    if (!ready) return;
    const available = cards.filter(card => !card.unavailable);
    if (!available.length) return;
    let mounted = true, running = false, pending = false;
    const refresh = async () => {
      if (!focusManager.isFocused()) return;
      if (running) {
        pending = true;
        return;
      }
      running = true;
      do {
        pending = false;
        const results = await Promise.all(available.map(async ({ id }): Promise<[string, Preview]> => {
          try {
            return [id, { url: await stylePreview(id) }];
          } catch (error) {
            return [id, { error: error instanceof Error ? error.message : String(error) }];
          }
        }));
        if (!mounted) return;
        setPreviews(Object.fromEntries(results));
      } while (pending && focusManager.isFocused());
      running = false;
    };
    const off = subscribePreview(refresh);
    // Shell invalidates queries on return. These images are local state.
    const resume = focusManager.subscribe(focused => { if (focused) void refresh(); });
    void refresh();
    return () => { mounted = false; off(); resume(); };
  }, [cards, ready]);
  return <div className="tiles" role={label ? 'group' : undefined} aria-label={label}>
    {cards.map(card => tile(card, previews[card.id]))}
  </div>;
}

function OtherDevice({ name, count, children }: { name: string; count: number; children: ReactNode }) {
  const [open, setOpen] = useState(false);
  return <details className="device-styles" onToggle={event => setOpen(event.currentTarget.open)}>
    <summary>{name} ({count})</summary>
    {open && children}
  </details>;
}

export function StyleList({ disabled }: { disabled: boolean }) {
  const draft = useSettingsDraft();
  const catalog = useQuery({
    queryKey: ['styles', 'catalog'],
    queryFn: loadStyleCatalog,
  });
  const presentation = draft?.saved.presentation != null;
  const themes = draft?.saved.themes;
  const { devices, unavailable } = useMemo(() => {
    const cards = styleCards(catalog.data ?? [], presentation);
    const sizes = new Map(themes?.map(theme => [theme.id, Math.max(theme.width, theme.height)]));
    const devices = [
      { name: 'TURZX 3.5-inch', styles: cards.filter(card => sizes.get(card.id) === 480) },
      { name: 'TURZX 9.2-inch', styles: cards.filter(card => sizes.get(card.id) === 1920) },
    ];
    const unavailable = cards.filter(card => sizes.get(card.id) !== 480 && sizes.get(card.id) !== 1920);
    return { devices, unavailable };
  }, [catalog.data, presentation, themes]);
  if (!draft) return null;
  const compatible = new Set(draft.saved.compatibleThemeIDs);
  const themed = !!draft.saved.themes?.length;
  const canUse = (card: StyleDefinition) => !card.unavailable && (!themed || compatible.has(card.id));
  const selectedID = themed ? draft.style : draft.style.toLowerCase();
  const tile = (card: StyleCard, preview?: Preview) => {
    const selected = card.id === selectedID;
    const name = card.builtin ? card.name.replace(' 3.5"', '') : card.name;
    return <article key={card.id} aria-label={name}>
      <button type="button" className="choose" aria-label={name} aria-pressed={selected}
        disabled={!canUse(card) || draft.saving || disabled}
        onClick={() => !selected && draft.setStyle(themed ? card.id : card.name)}>
        <span className="thumb">
          {card.unavailable ? 'Style unavailable' : preview?.url
            ? <img src={preview.url} alt={name+' preview'}/>
            : preview?.error ?? 'No image yet.'}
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
  const current = devices.filter(device => device.styles.some(canUse));
  const tiles = (cards: StyleCard[], label?: string) =>
    <StyleTiles cards={cards} label={label} ready={!catalog.isPending} tile={tile} />;
  return <Stack gap="md">
    {errors}
    {current.map(({ name, styles }) => <Stack key={name} gap="xs">
      <Group justify="space-between" gap="xs">
        <Text component="h4" size="sm" fw={600}>{name} ({styles.length})</Text>
        {current.length === 1 && <Text size="xs" fw={600} c="var(--dashboard-mint)">Current device</Text>}
      </Group>
      {tiles(styles, 'Compatible styles')}
    </Stack>)}
    {devices.filter(device => !current.includes(device)).map(({ name, styles }) =>
      <OtherDevice key={name} name={name} count={styles.length}>{tiles(styles, name)}</OtherDevice>)}
    {unavailable.length > 0 && tiles(unavailable)}
  </Stack>;
}
