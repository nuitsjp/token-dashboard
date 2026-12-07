import type { Page } from '@playwright/test';
import type { FrameRequest, RecordedFrame } from '../../../bindings/token-monitor-turzx/internal/display/models';

export type DeviceFrame = { request: FrameRequest; png: string; device: string; outputFormat?: string };

export async function fetchRecordedFrames(serverUrl: string, afterID = 0): Promise<RecordedFrame[]> {
  const response = await fetch(`${serverUrl}/wails/runtime`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'x-wails-client-id': 'e2e-frames' },
    body: JSON.stringify({
      object: 0,
      method: 0,
      args: {
        'call-id': crypto.randomUUID(),
        methodName: 'token-monitor-turzx/internal/display.Service.RecordedFrames',
        args: [afterID],
      },
    }),
  });
  if (!response.ok) throw new Error(`RecordedFrames failed: ${response.status} ${await response.text()}`);
  return (await response.json()) as RecordedFrame[];
}

export function startFrameWatcher(getUrl: () => string | undefined, onFrame: (frame: RecordedFrame) => void) {
  let lastID = 0;
  let stopped = false;
  let polling = false;
  const poll = async () => {
    if (stopped || polling) return;
    const url = getUrl();
    if (!url) return;
    polling = true;
    try {
      const items = await fetchRecordedFrames(url, lastID);
      for (const item of items) {
        if (item.id > lastID) {
          lastID = item.id;
          onFrame(item);
        }
      }
    } catch { /* Server may be restarting or stopped. */ } finally {
      polling = false;
    }
  };
  const timer = setInterval(() => { void poll(); }, 80);
  return {
    reset: () => { lastID = 0; },
    sync: () => poll(),
    stop: () => { stopped = true; clearInterval(timer); },
  };
}

// Compare every device pixel (RGB565 LE) against the shifted, upright PNG; the device applies its rotation.
// The preview's corner is also the expected fill for every clipped row/column.
export async function checkDeviceShift(page: Page, frames: DeviceFrame[]) {
  return page.evaluate(async frames => {
    const decodePNG = async (base64: string) => {
      const image = new Image(); image.src = `data:image/png;base64,${base64}`;
      await image.decode();
      const canvas = document.createElement('canvas'); canvas.width = image.width; canvas.height = image.height;
      const context = canvas.getContext('2d')!; context.drawImage(image, 0, 0);
      return { width: image.width, height: image.height, data: context.getImageData(0, 0, image.width, image.height).data };
    };
    const decodeBase64 = (b64: string) => {
      const bin = atob(b64);
      const out = new Uint8Array(bin.length);
      for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
      return out;
    };
    for (const frame of frames) {
      const preview = await decodePNG(frame.png);
      const r = frame.request;
      if (preview.width !== r.width || preview.height !== r.height) throw new Error('Wrong PNG dimensions');
      if (frame.outputFormat === 'rgb565' || r.outputFormat === 'rgb565') {
        const rgb = decodeBase64(frame.device);
        if (rgb.length !== r.width * r.height * 2) throw new Error(`Wrong RGB565 length: ${rgb.length}`);
        for (let y = 0; y < r.height; y++) for (let x = 0; x < r.width; x++) {
          const sx = x - r.shiftX, sy = y - r.shiftY;
          const source = sx < 0 || sy < 0 || sx >= r.width || sy >= r.height ? 0 : (sy * r.width + sx) * 4;
          const expected = ((preview.data[source] >> 3) << 11) | ((preview.data[source + 1] >> 2) << 5) | (preview.data[source + 2] >> 3);
          const off = (y * r.width + x) * 2;
          const actual = rgb[off] | (rgb[off + 1] << 8);
          if (expected !== actual) throw new Error(`RGB565 mismatch: ${r.theme}, reverse=${r.reverse180}, shift=${r.shiftX},${r.shiftY}, pixel=${x},${y}`);
        }
      } else {
        const device = await decodePNG(frame.device);
        if (device.width !== r.width || device.height !== r.height) throw new Error('Wrong device PNG dimensions');
        for (let y = 0; y < r.height; y++) for (let x = 0; x < r.width; x++) {
          const sx = x - r.shiftX, sy = y - r.shiftY;
          const source = sx < 0 || sy < 0 || sx >= r.width || sy >= r.height ? 0 : (sy * r.width + sx) * 4;
          const target = (y * r.width + x) * 4;
          for (let channel = 0; channel < 4; channel++) {
            if (preview.data[source + channel] !== device.data[target + channel]) throw new Error(`Pixel mismatch: ${r.theme}, shift=${r.shiftX},${r.shiftY}, pixel=${x},${y}`);
          }
        }
      }
    }
  }, frames);
}

// Legacy alias kept for tests importing checkPNGShift.
export const checkPNGShift = checkDeviceShift;
export type PNGFrame = DeviceFrame;

// The PNG for the preview and the JPEG for the TURZX.
export type Frame = { png: string; jpeg: string };

// The shift of each frame, and the colour of the JPEG where the shift leaves a gap (display pixel 1,1).
export async function measure(page: Page, frames: Frame[]) {
  return page.evaluate(async frames => {
    const decode = async (type: string, data: string) => {
      const image = new Image();
      image.src = `data:image/${type};base64,${data}`;
      await image.decode();
      const canvas = document.createElement('canvas');
      canvas.width = image.width;
      canvas.height = image.height;
      const context = canvas.getContext('2d')!;
      context.drawImage(image, 0, 0);
      return { width: image.width, height: image.height, data: context.getImageData(0, 0, image.width, image.height).data };
    };
    const result: { shift: number[]; gap: number[] }[] = [];
    for (const frame of frames) {
      const [png, jpeg] = await Promise.all([decode('png', frame.png), decode('jpeg', frame.jpeg)]);
      // The display pixel (x, y) is the JPEG pixel (461 - y, x): the JPEG is turned clockwise.
      const shown = (x: number, y: number, channel: number) => jpeg.data[(x * jpeg.width + (jpeg.width - 1 - y)) * 4 + channel];
      let best = [0, 0];
      let least = Infinity;
      for (let dx = -6; dx <= 6; dx++) for (let dy = -6; dy <= 6; dy++) {
        let error = 0;
        for (let y = 20; y < png.height - 20; y += 6) for (let x = 20; x < png.width - 20; x += 6) {
          const source = ((y - dy) * png.width + (x - dx)) * 4;
          error += Math.abs(png.data[source] - shown(x, y, 0)) + Math.abs(png.data[source + 1] - shown(x, y, 1));
        }
        if (error < least) { least = error; best = [dx, dy]; }
      }
      result.push({ shift: best, gap: [0, 1, 2].map(channel => shown(1, 1, channel)) });
    }
    return result;
  }, frames);
}
