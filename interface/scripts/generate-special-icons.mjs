// Generates the icons of the nodes outside a lab, <icon>-special.svg, from the
// node icons in public/icons/nodes. The background of an icon becomes a dashed
// outline, and its glyph takes the colour the background had.
// Usage: node scripts/generate-special-icons.mjs
import {readdir, readFile, writeFile} from 'node:fs/promises';

const directory = new URL('../public/icons/nodes/', import.meta.url);

// The icons are drawn around the center of a 64 x 64 grid
const CENTER = 32;

// A point thinner than the lines of the glyphs, which are 2.6 wide
const OUTLINE_WIDTH = 1.6;

// The colour of the glyphs, on the filled backgrounds
const GLYPH_COLOR = '#0f1a17';

// The outline counts as 48 long, so its 16 dashes close evenly on any shape,
// two on each side of an octagon
const DASHES = 'pathLength="48" stroke-dasharray="1.8 1.2"';

const icons = (await readdir(directory)).filter(
  file => file.endsWith('.svg') && !/-(stopped|special)\.svg$/.test(file),
);

for (const file of icons) {
  const icon = await readFile(new URL(file, directory), 'utf8');

  // The background is the first shape filled with the icon's colour
  const background = icon.match(
    /<(circle|path)\b[^>]*fill="currentColor"[^>]*\/>/,
  )?.[0];
  if (!background) throw new Error(`${file} has no background to outline`);

  // Shrunk by half a line, so the outline is as large as the filled background
  const scale = round(
    (extentOf(background) - OUTLINE_WIDTH / 2) / extentOf(background),
  );
  const outline = background.replace(
    'fill="currentColor"',
    `fill="none" stroke="currentColor" stroke-width="${round(OUTLINE_WIDTH / scale)}" ${DASHES} ` +
      `transform="translate(${CENTER} ${CENTER}) scale(${scale}) translate(-${CENTER} -${CENTER})"`,
  );

  const special = icon
    .replace(background, outline)
    .replaceAll(GLYPH_COLOR, 'currentColor');
  await writeFile(
    new URL(file.replace(/\.svg$/, '-special.svg'), directory),
    special,
  );
}

console.log(`Generated ${icons.length} icons`);

// How far a background reaches from the center, its radius or the farthest
// point of its path
function extentOf(shape) {
  const radius = shape.match(/\br="([\d.]+)"/);
  if (radius) return Number(radius[1]);

  const points = shape.match(/\bd="([^"]*)"/)[1].match(/[\d.]+/g);
  return Math.max(...points.map(point => Math.abs(Number(point) - CENTER)));
}

function round(value) {
  return Math.round(value * 1000) / 1000;
}
