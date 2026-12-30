// The picture GitHub shows for a link to the repository (1280 x 640), from
// the picture of Disk space's map:
//   BROWSER=/path/to/chromium node design/social.mjs <map.jpg> <out.png>
import { readFileSync } from 'node:fs';
import { chromium } from '@playwright/test';

const [picture, out] = process.argv.slice(2);
if (!picture || !out) throw new Error('usage: social.mjs map.jpg out.png');
const face = (file, weight) =>
  `@font-face{font-family:Plex;font-weight:${weight};src:url(data:font/woff2;base64,${readFileSync(new URL(`../../../web/src/assets/fonts/${file}`, import.meta.url)).toString('base64')})}`;
const browser = await chromium.launch({ executablePath: process.env.BROWSER });
const page = await browser.newPage({ viewport: { width: 1280, height: 640 } });
await page.setContent(`<style>
${face('IBMPlexSans-SemiBold-Latin1.woff2', 600)}${face('IBMPlexSans-Regular-Latin1.woff2', 400)}
body{margin:0;width:1280px;height:640px;overflow:hidden;background:#14120f;color:#ede6da;font-family:Plex,sans-serif;position:relative}
.t{position:absolute;left:64px;top:0;bottom:0;width:440px;display:flex;flex-direction:column;justify-content:center}
h1{font-size:76px;line-height:1;margin:0 0 20px;font-weight:600}
p{font-size:29px;line-height:1.35;margin:0 0 28px;color:#ede6da}
small{font-size:21px;line-height:1.5;color:#a39a8c}
i{display:block;width:96px;height:6px;border-radius:3px;background:linear-gradient(90deg,#f59e0b,#ea580c);margin-bottom:32px}
img{position:absolute;left:560px;top:60px;width:900px;border-radius:12px;border:1px solid #38322a}
</style><div class="t"><i></i><h1>Hearth</h1><p>A light, local system manager for Debian.</p><small>See what fills the disk. Free it safely.<br>Take it back if you change your mind.</small></div>
<img alt="" src="data:image/jpeg;base64,${readFileSync(picture).toString('base64')}">`);
await page.waitForFunction(() => document.images[0].complete);
await page.evaluate(() => document.fonts.ready);
await page.screenshot({ path: out });
await browser.close();
