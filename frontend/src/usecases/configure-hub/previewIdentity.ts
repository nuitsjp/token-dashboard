// The browser mock uses Studio PC as its sample OS hostname.
export const sampleHost = 'Studio PC';

export function previewId(key: string) {
  const storageKey = 'connection-preview.id.' + key;
  const saved = localStorage.getItem(storageKey);
  if (saved) return saved;
  const id = crypto.randomUUID();
  localStorage.setItem(storageKey, id);
  return id;
}

export const localHubId = previewId('local-hub');
export const remoteHubId = previewId('remote-hub');
export const officeHubId = previewId('office-hub');
export const upstreamHubId = previewId('upstream-hub');
