// Seeded generators for the WebView property tests. FENNEC_PROPTEST_SEED
// replays a reported failure; FENNEC_PROPTEST_SCALE multiplies run counts.
const SEED = Number(process.env.FENNEC_PROPTEST_SEED) || Date.now();
const SCALE = Number(process.env.FENNEC_PROPTEST_SCALE) || 1;

const runs = n => Math.max(1, Math.ceil(n * SCALE));

function generator(seed) {
  let state = seed >>> 0;
  const next = () => {
    state = (state + 0x6d2b79f5) >>> 0;
    let t = state;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
  const int = n => Math.floor(next() * n);
  const pick = values => values[int(values.length)];
  const bool = () => next() < 0.5;
  const subset = values => values.filter(() => bool());
  const multibyte = () => pick(['é', 'ß', 'Ж', 'λ', 'ø', '😀', '👩‍💻', '…', '—']);
  const text = max => Array.from({ length: int(max + 1) }, () => (int(6) ? pick('abcdefghijklmnopqrstuvwxyz ABCXYZ0123456789-_.:|/'.split('')) : multibyte())).join('');
  return { int, pick, bool, subset, text };
}

// property runs body(r, seed) for n seeded cases and tags failures with the seed.
function property(n, body) {
  for (let run = 0; run < runs(n); run++) {
    const seed = SEED + run;
    try {
      body(generator(seed), seed);
    } catch (error) {
      error.message = `seed ${seed}: ${error.message}`;
      throw error;
    }
  }
}

async function propertyAsync(n, body) {
  for (let run = 0; run < runs(n); run++) {
    const seed = SEED + run;
    try {
      await body(generator(seed), seed);
    } catch (error) {
      error.message = `seed ${seed}: ${error.message}`;
      throw error;
    }
  }
}

module.exports = { property, propertyAsync };
