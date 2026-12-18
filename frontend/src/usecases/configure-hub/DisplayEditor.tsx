import { useRef, useState, type ReactNode } from 'react';
import type { View, Display } from '@bindings/token-monitor-turzx/internal/settings/models';
import type { LimitContract, ServiceChoice, Theme } from '@bindings/token-monitor-turzx/internal/display/models';
import { SwitchButton } from '../../shared/SwitchButton';
import './DisplayEditor.css';

const paths = [
  'M3 3v18h18M8 16v-4m5 4V6m5 10V9',
  'M3 4h18v13H3zM12 17v4M8 21h8',
  'M3 4h18v16H3zM3 9h18M10 9v11',
  'M9 3h6v6H9zM3 16h6v5H3zM15 16h6v5h-6zM12 9v4M6 16v-3h12v3',
  'M4 17h16l-2-4V9a6 6 0 0 0-12 0v4zM10 20q2 3 4 0',
  'M3 6h10m4 0h4M3 12h4m4 0h10M3 18h10m4 0h4M15 4v4M9 10v4M15 16v4',
  'M12 3 3 8l9 5 9-5zM3 12l9 5 9-5M3 16l9 5 9-5',
  'M4 5h16M4 12h16M4 19h16',
  'M12 3 4 6v6q1 6 8 9 7-3 8-9V6zM9 12l2 2 4-5',
  'M6 17v-6m6 8V5m6 10V9',
  'M3 6h18M9 6V3h6v3M6 6l1 15h10l1-15M10 10v7m4-7v7',
];
function icon(i: number) {
  return (
    <svg
      aria-hidden
      width="19"
      height="19"
      viewBox="0 0 24 24"
      stroke="currentColor"
      strokeWidth="1.8"
      strokeLinecap="round"
      strokeLinejoin="round"
      fill="none"
    >
      <path d={paths[i]} />
    </svg>
  );
}
const pages = ['Dashboard', 'USB Display', 'Desktop Widget', 'Connection', 'Notifications', 'General'];
const groups = ['Device', 'Style', 'Content', 'Screen protection'];
const colors = ['#ff9f78', '#76dec0', '#83baff', '#bf9fff'];
function Screen({
  theme,
  limits,
  services,
}: {
  theme: Theme;
  limits: LimitContract[];
  services: ServiceChoice[];
}) {
  const small = theme.width < 1000;
  const bars = theme.dataLayout.includes('bars');
  const service = small ? services.find((s) => s.enabled) : undefined;
  const items = limits.flatMap(
    (c, i) =>
      c.windows
        ?.filter((w) => w.shown && (!small || service?.id === c.provider))
        .map((w) => ({
          ...w,
          provider: c.provider,
          color: theme.id === 'aurora' || theme.id === 'terminal' ? '#62eccc' : colors[i % colors.length],
        })) ?? [],
  );
  return (
    <div
      className={'readout ' + (small ? 'compact ' : '') + (theme.height > theme.width ? 'portrait' : '')}
      style={{ aspectRatio: theme.width / theme.height }}
    >
      {(!small || (service && service.content !== 'Limits')) && (
        <div className="metrics">
          <span>
            Today <b>18,426,092</b> <em>$42.18</em>
          </span>
          {!small && (
            <>
              <span>
                Month <b>284,510,631</b> <em>$652.37</em>
              </span>
              <span>
                All time <b>1,482,709,327</b> <em>$3,418.90</em>
              </span>
            </>
          )}
        </div>
      )}
      {service?.content === 'Tokens' ? (
        <strong>{service.id} · Tokens</strong>
      ) : (
        <div className="meters">
          {items.length === 0
            ? 'No limits selected'
            : items.map((w) => (
                <div key={w.key} className="meter">
                  <b>
                    <i style={{ background: w.color }} />
                    {w.provider}
                  </b>
                  {bars ? (
                    <>
                      <strong>{w.remainingPercent}%</strong>
                      <div className="track">
                        <div style={{ background: w.color, width: w.remainingPercent + '%' }} />
                      </div>
                    </>
                  ) : (
                    <svg viewBox="0 0 120 94">
                      <g fill="none" strokeWidth="7" strokeLinecap="round">
                        <path d="M22 86 A50 50 0 1 1 98 86" stroke="#343b4d" />
                        <path
                          d="M22 86 A50 50 0 1 1 98 86"
                          pathLength="100"
                          strokeDasharray={w.remainingPercent + ' 100'}
                          stroke={w.color}
                        />
                      </g>
                      <text x="60" y="67" fill="white" textAnchor="middle" fontSize="23" fontWeight="600">
                        {w.remainingPercent}%
                      </text>
                    </svg>
                  )}
                  {w.name}
                </div>
              ))}
        </div>
      )}
    </div>
  );
}
function NumberRow({
  name,
  value,
  save,
  minutes = false,
  disabled = false,
}: {
  name: string;
  value: number;
  save: (v: number) => void;
  minutes?: boolean;
  disabled?: boolean;
}) {
  return (
    <label className="setting">
      {name}
      <span>
        <input
          aria-label={name}
          type="number"
          disabled={disabled}
          min={minutes ? 1 : 5}
          max={minutes ? 240 : 3600}
          required
          defaultValue={value}
          key={value}
          onKeyDown={(e) => {
            if (e.key === 'Enter') e.currentTarget.blur();
          }}
          onBlur={(e) => {
            if (e.target.validity.valid) save(e.target.valueAsNumber);
            else e.target.value = String(value);
          }}
        />{' '}
        {minutes ? 'min' : 'sec'}
      </span>
    </label>
  );
}
function toggle(label: string, value: boolean, change: () => void) {
  return (
    <div className="setting">
      {label}
      <SwitchButton role="switch" label={label} checked={value ? 'true' : 'false'} onClick={change} />
    </div>
  );
}
type DisplaySettings = Pick<
  View,
  'displayID' | 'limitStyle' | 'cycle' | 'cycleSeconds' | 'serviceCycleSeconds' | 'awayMinutes' | 'presentation'
>;
export function DisplayEditor({
  settings: s,
  displays,
  builtin,
  added,
  limits,
  services,
  onChange,
  onDevice,
  onLimits,
  onServices,
  onAdd,
  onDelete,
  footer,
}: {
  settings: DisplaySettings;
  displays: Display[];
  builtin: Theme[];
  added: Theme[];
  limits: LimitContract[];
  services: ServiceChoice[];
  onChange: (patch: Partial<DisplaySettings>) => void;
  onDevice: (id: string) => void;
  onLimits: (limits: LimitContract[]) => void;
  onServices: (services: ServiceChoice[]) => void;
  onAdd: () => void;
  onDelete: (id: string) => void;
  footer: ReactNode;
}) {
  const [tab, setTab] = useState('Style');
  const dialog = useRef<HTMLDialogElement>(null);
  const [target, setTarget] = useState<Theme>();
  const device = displays.find((d) => d.deviceID === s.displayID)!;
  const custom = added.filter((t) => t.width === builtin[0].width);
  const themes = [...builtin, ...custom];
  const current = themes.find((t) => t.id === s.limitStyle)!;
  const small = current.width < 1000;
  const p = s.presentation;
  const summaries = [
    device.name,
    current.name,
    small
      ? 'Page interval · ' + s.serviceCycleSeconds + ' s'
      : s.cycle
        ? 'Cycle · ' + s.cycleSeconds + ' s'
        : 'Cycle off',
    'Away · ' + s.awayMinutes + ' min',
  ];
  return (
    <div className="usb">
      <aside>
        <div className="brand">
          <span>{icon(9)}</span>Token Dashboard
        </div>
        {pages.map((name, i) => (
          <div key={name}>
            {[0, 1, 3].includes(i) && <small>{i === 0 ? 'MONITOR' : i === 1 ? 'DISPLAY' : 'SYSTEM'}</small>}
            <div className={'menu ' + (i === 1 ? 'active' : '')} aria-current={i === 1 ? 'page' : undefined}>
              {icon(i)}
              {name}
            </div>
          </div>
        ))}
        <footer>{footer}</footer>
      </aside>
      <main>
        <header>
          <h1>USB Display</h1>
          <div>
            <span className="connected">{device.connected ? 'Connected' : 'Disconnected'}</span>
            {device.name}
          </div>
        </header>
        <div className="columns">
          <div className="left">
            <section>
              <header>
                <h2>Preview</h2>
                <span>{current.name}</span>
              </header>
              <div aria-label="Display preview" role="img">
                <Screen theme={current} limits={limits} services={services} />
              </div>
            </section>
            <section>
              <h2>Display settings</h2>
              {groups.map((name, i) => (
                <button key={name} className="category" aria-pressed={tab === name} onClick={() => setTab(name)}>
                  {icon([1, 6, 7, 8][i])}
                  {name}
                  <span>{summaries[i]}</span>›
                </button>
              ))}
            </section>
          </div>
          <section className="editor" key={tab + device.deviceID}>
            <header>
              <h2>{tab}</h2>
              {tab === 'Style' && (
                <button className="add" disabled={custom.length > 0} onClick={onAdd}>
                  ＋ Add style
                </button>
              )}
            </header>
            {tab === 'Device' && (
              <>
                <label className="setting">
                  Output device
                  <select value={s.displayID} onChange={(e) => onDevice(e.target.value)}>
                    {displays.map((d) => (
                      <option key={d.deviceID} value={d.deviceID}>
                        {d.name}
                      </option>
                    ))}
                  </select>
                </label>
                <div className="setting">
                  USB connection
                  <span className="connected">{device.connected ? 'Connected' : 'Disconnected'}</span>
                </div>
                {small && p && (
                  <>
                    {toggle('Rotate 180°', p.reverse180, () =>
                      onChange({ presentation: { ...p, reverse180: !p.reverse180 } }),
                    )}
                    {toggle('Blank on update', p.blankOnUpdate, () =>
                      onChange({ presentation: { ...p, blankOnUpdate: !p.blankOnUpdate } }),
                    )}
                  </>
                )}
              </>
            )}
            {tab === 'Style' && (
              <>
                <p>Choose a style for {device.name}.</p>
                <div className="tiles">
                  {themes.map((t) => {
                    const selected = t.id === s.limitStyle;
                    const removable = custom.includes(t);
                    return (
                      <article key={t.id} className={selected ? 'selected' : ''}>
                        <button
                          className="tile"
                          aria-label={t.name}
                          aria-pressed={selected}
                          onClick={() => onChange({ limitStyle: t.id })}
                        >
                          <div className="thumb" aria-hidden>
                            <Screen theme={t} limits={limits} services={services} />
                          </div>
                          <strong>{t.name}</strong>
                          <div>
                            {removable ? 'Custom' : 'Built-in'} {selected && <b>✓ In use</b>}
                          </div>
                        </button>
                        {removable && (
                          <>
                            <button
                              className="remove"
                              aria-label={'Delete ' + t.name}
                              disabled={selected}
                              onClick={() => {
                                setTarget(t);
                                dialog.current?.showModal();
                              }}
                            >
                              {icon(10)}
                            </button>
                            {selected && <p>Switch to another style before deleting.</p>}
                          </>
                        )}
                      </article>
                    );
                  })}
                </div>
                <dialog ref={dialog} aria-label="Delete style">
                  <h2>Delete {target?.name}?</h2>
                  <form method="dialog">
                    <button>Cancel</button>
                    <button className="danger" onClick={() => target && onDelete(target.id)}>
                      Delete
                    </button>
                  </form>
                </dialog>
              </>
            )}
            {tab === 'Content' && (
              <>
                {small && p && (
                  <>
                    {toggle('Skip full 5h or missing limits', p.skipFull5h, () =>
                      onChange({ presentation: { ...p, skipFull5h: !p.skipFull5h } }),
                    )}
                    <details>
                      <summary>Service content</summary>
                      {services.map((v) => (
                        <div key={v.id} className="service">
                          {toggle(v.id, v.enabled, () =>
                            onServices(services.map((a) => (a === v ? { ...a, enabled: !v.enabled } : a))),
                          )}
                          <select
                            aria-label={v.id + ' display content'}
                            disabled={!v.enabled}
                            value={v.content}
                            onChange={(e) =>
                              onServices(services.map((a) => (a === v ? { ...a, content: e.target.value } : a)))
                            }
                          >
                            {['Both', 'Limits', 'Tokens'].map((n) => (
                              <option key={n}>{n}</option>
                            ))}
                          </select>
                        </div>
                      ))}
                    </details>
                  </>
                )}
                {small ? (
                  <NumberRow
                    name="Page interval"
                    value={s.serviceCycleSeconds}
                    save={(serviceCycleSeconds) => onChange({ serviceCycleSeconds })}
                  />
                ) : (
                  <>
                    {toggle('Cycle', s.cycle, () => onChange({ cycle: !s.cycle }))}
                    <NumberRow
                      name="Cycle time"
                      disabled={!s.cycle}
                      value={s.cycleSeconds}
                      save={(cycleSeconds) => onChange({ cycleSeconds })}
                    />
                  </>
                )}
                <h3>Usage Limits</h3>
                {limits.map((c) => (
                  <div key={c.provider} className="contract">
                    <strong>{c.provider}</strong> <span>{c.plan}</span>
                    {c.windows?.map((w) => (
                      <label key={w.key}>
                        <input
                          type="checkbox"
                          checked={w.shown}
                          onChange={() =>
                            onLimits(
                              limits.map((a) =>
                                a === c
                                  ? {
                                      ...a,
                                      windows: a.windows!.map((b) => (b === w ? { ...b, shown: !b.shown } : b)),
                                    }
                                  : a,
                              ),
                            )
                          }
                        />
                        {w.name}
                        <span>{w.remainingPercent}%</span>
                      </label>
                    ))}
                  </div>
                ))}
              </>
            )}
            {tab === 'Screen protection' && (
              <>
                <NumberRow
                  name="Away time"
                  minutes
                  value={s.awayMinutes}
                  save={(awayMinutes) => onChange({ awayMinutes })}
                />
                <p>Turn off the display after inactivity. Applies to all displays.</p>
              </>
            )}
          </section>
        </div>
      </main>
    </div>
  );
}
