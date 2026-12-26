const ULID_CHARS = '0123456789ABCDEFGHJKMNPQRSTVWXYZ';

export function newULID(nowMs = Date.now()) {
  let t = Math.max(0, Math.floor(nowMs));
  let timePart = '';
  for (let i = 0; i < 10; i++) {
    timePart = ULID_CHARS[t % 32] + timePart;
    t = Math.floor(t / 32);
  }
  const rand = new Uint8Array(16);
  if (globalThis.crypto?.getRandomValues) {
    globalThis.crypto.getRandomValues(rand);
  } else {
    for (let i = 0; i < 16; i++) rand[i] = Math.floor(Math.random() * 256);
  }
  let randPart = '';
  for (let i = 0; i < 16; i++) {
    randPart += ULID_CHARS[rand[i] % 32];
  }
  return timePart + randPart;
}

export async function sha256Hex(buf) {
  if (!globalThis.crypto?.subtle) return '';
  const digest = await globalThis.crypto.subtle.digest('SHA-256', buf);
  return Array.from(new Uint8Array(digest))
    .map(b => b.toString(16).padStart(2, '0'))
    .join('');
}

export async function readImageDims(blob) {
  try {
    if (globalThis.createImageBitmap) {
      const bmp = await createImageBitmap(blob);
      const dims = { width: bmp.width, height: bmp.height };
      bmp.close?.();
      return dims;
    }
  } catch {
    // ignore decode failure
  }
  return { width: 0, height: 0 };
}
