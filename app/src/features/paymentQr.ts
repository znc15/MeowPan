// QR Code version 9-L, byte mode, mask 0. The payload stays in the checkout tab.
function multiply(a: number, b: number) {
  let v = 0;
  for (; b; b >>= 1) {
    if (b & 1) v ^= a;
    a = (a << 1) ^ (a & 128 ? 0x11d : 0);
  }
  return v;
}

function parity(block: number[]) {
  const polynomial = [1];
  for (let i = 0, root = 1; i < 30; i++, root = multiply(root, 2)) {
    polynomial.push(0);
    for (let j = polynomial.length - 1; j > 0; j--)
      polynomial[j] ^= multiply(polynomial[j - 1], root);
  }
  const data = block.concat(Array<number>(30).fill(0));
  for (let i = 0; i < block.length; i++) {
    const factor = data[i];
    for (let j = 0; j <= 30; j++) data[i + j] ^= multiply(factor, polynomial[j]);
  }
  return data.slice(block.length);
}

export function paymentQr(link: string) {
  const bytes = new TextEncoder().encode(link);
  if (bytes.length > 230) return null;
  const data = [0x40 | (bytes.length >> 4)];
  let tail = bytes.length & 15;
  for (const byte of bytes) {
    data.push((tail << 4) | (byte >> 4));
    tail = byte & 15;
  }
  data.push(tail << 4);
  for (let i = 0; data.length < 232; i++) data.push(i % 2 ? 0x11 : 0xec);
  const left = data.slice(0, 116),
    right = data.slice(116);
  const second = right.concat(parity(right));
  const words = left.concat(parity(left)).flatMap((v, i) => [v, second[i]]);
  const m = Array.from({ length: 53 }, () => Array<number>(53).fill(-1));
  for (let i = 0; i < 53; i++) m[6][i] = m[i][6] = 1 - (i % 2);
  for (const [x, y] of [
    [3, 3],
    [49, 3],
    [3, 49],
  ]) {
    for (let j = -4; j <= 4; j++)
      for (let i = -4; i <= 4; i++) {
        if (m[y + j]?.[x + i] === undefined) continue;
        const d = Math.max(Math.abs(i), Math.abs(j));
        m[y + j][x + i] = +(d !== 2 && d !== 4);
      }
  }
  for (const y of [6, 26, 46])
    for (const x of [6, 26, 46]) {
      if ((x === 6 && y !== 26) || (y === 6 && x !== 26)) continue;
      for (let j = -2; j <= 2; j++)
        for (let i = -2; i <= 2; i++) m[y + j][x + i] = +(Math.max(Math.abs(i), Math.abs(j)) !== 1);
    }
  for (let i = 0; i < 18; i++) {
    const a = 42 + (i % 3),
      b = Math.floor(i / 3);
    m[a][b] = m[b][a] = (0x09a99 >> i) & 1;
  }
  for (let i = 0; i < 15; i++) {
    const bit = (0x77c4 >> i) & 1;
    m[i < 6 ? i : i < 8 ? i + 1 : 53 - 15 + i][8] = bit;
    m[8][i < 8 ? 52 - i : i === 8 ? 7 : 14 - i] = bit;
  }
  m[45][8] = 1;
  let index = 0,
    up = true;
  for (let x = 52; x > 0; x -= 2) {
    if (x === 6) x--;
    for (let j = 0; j < 53; j++) {
      const y = up ? 52 - j : j;
      for (const col of [x, x - 1]) {
        if (m[y][col] !== -1) continue;
        m[y][col] = ((words[index >> 3] >> (7 - (index % 8))) & 1) ^ +((col + y) % 2 === 0);
        index++;
      }
    }
    up = !up;
  }
  return m;
}
