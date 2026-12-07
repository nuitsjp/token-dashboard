import { useEffect, useMemo, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Badge, Card, Group, Image, Stack, Text } from '@mantine/core';
import { stylePreview, subscribePreview } from '../../features/display/queries';
import { getSettings } from '../../features/settings/queries';
import { compiledStyles, loadStyleCatalog, type StyleDefinition } from '../../features/styles/catalog';
import { DeleteStyle } from '../delete-style/DeleteStyle';
import { ErrorNotice } from '../../shared/ErrorNotice';

const legacyBuiltins = [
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

export function StyleList() {
  const settings = useQuery(getSettings());
  const catalog = useQuery({
    queryKey: ['styles', 'catalog'],
    queryFn: loadStyleCatalog,
  });
  const presentation = settings.data?.presentation != null;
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
          await Promise.all(current.map(async card => {
            try {
              const url = await stylePreview(card.id);
              if (!mountedRef.current) return;
              setImages(prev => (prev[card.id] === url ? prev : { ...prev, [card.id]: url }));
              setFailures(prev => {
                if (!(card.id in prev)) return prev;
                const next = { ...prev };
                delete next[card.id];
                return next;
              });
            } catch (error) {
              if (!mountedRef.current) return;
              const message = error instanceof Error ? error.message : String(error);
              setFailures(prev => (prev[card.id] === message ? prev : { ...prev, [card.id]: message }));
              setImages(prev => {
                if (!(card.id in prev)) return prev;
                const next = { ...prev };
                delete next[card.id];
                return next;
              });
            }
          }));
        } while (pendingRef.current && mountedRef.current);
      } finally {
        runningRef.current = false;
      }
    };
    void run();
  }, [cards, revision]);
  const inUse = settings.data ? (settings.data.limitStyle || 'Gauges') : undefined;
  const selectedID = inUse === 'Gauges' || inUse === 'Bars' ? inUse.toLowerCase() : inUse;
  return <Stack gap="md">
    <ErrorNotice error={catalog.error ?? settings.error} />
    {cards.map(card => <Card key={card.id} component="article" aria-label={card.name} withBorder padding="md">
      <Group gap="sm" mb="sm" justify="space-between">
        <Group gap="sm">
        <Text fw={700}>{card.name}</Text>
        {card.builtin && <Badge variant="light" color="gray" tt="none">Built-in</Badge>}
        {card.id === selectedID && <Badge variant="light" tt="none">In use</Badge>}
        </Group>
        {!card.builtin && <DeleteStyle style={card} active={card.id === selectedID} />}
      </Group>
      {images[card.id]
        ? <Image src={images[card.id]} alt={`${card.name} preview`} radius="sm" fit="contain" style={{ width: '100%', maxHeight: 360, objectFit: 'contain' }} />
        : <Text size="sm" c={failures[card.id] ? 'red' : 'dimmed'}>{failures[card.id] ?? 'No image yet.'}</Text>}
    </Card>)}
  </Stack>;
}
