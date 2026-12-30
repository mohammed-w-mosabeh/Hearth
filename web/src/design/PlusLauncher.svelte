<script lang="ts">
  import Icon from '../components/Icon.svelte';
  import { tr } from './tr';
  import { groups, hosts, imported, tone, word, type Tile } from './plusdata';

  // Prototypes of the Launcher (docs/specs/plus.md C8), on invented services.
  let { screen }: { screen: string } = $props();
</script>

{#snippet tile(s: Tile, edit = false)}
  <a class="p-tile" class:down={tone[s.state] === 'd-crit'} href="#/launcher" draggable={edit}>
    <span class="p-ico" aria-hidden="true">{#if s.icon}<Icon name={s.icon} size={20} />{:else}{s.name[0]}{/if}</span>
    <span class="p-main">
      <strong><bdi>{s.name}</bdi></strong>
      <span class="p-state {tone[s.state]}">{word(s.state)}{#if s.ms} · <bdi class="mono">{s.ms} ms</bdi>{/if}</span>
    </span>
    {#if edit}<span class="d-muted" aria-hidden="true">⠿</span>{:else if s.pin}<kbd>{s.pin}</kbd>{/if}
    {#if s.card}
      <span class="p-nums">{#each s.card as c (c[1])}<span><b class="mono">{c[0]}</b> {tr(c[1], c[2])}</span>{/each}</span>
    {/if}
  </a>
{/snippet}

{#snippet board(edit = false)}
  {#each groups as g (g.en)}
    <section class="p-group">
      <h2>{#if edit}<span class="d-muted" aria-hidden="true">⠿ </span>{/if}{tr(g.en, g.ar)} <span class="d-muted">{g.tiles.length}</span></h2>
      <div class="p-tiles">{#each g.tiles as s (s.name)}{@render tile(s, edit)}{/each}</div>
    </section>
  {/each}
{/snippet}

{#if screen === 'plus-launcher' || screen === 'plus-launcher-why'}
  <div class={screen.endsWith('why') ? 'd-split' : ''}>
    <div class="d-page">
      <div class="d-head">
        <h1>{tr('Launcher', 'بوابة التطبيقات')}</h1>
        <div class="d-row"><button type="button" class="d-btn">{tr('Arrange', 'ترتيب')}</button><button type="button" class="d-btn primary">{tr('Add service', 'إضافة خدمة')}</button></div>
      </div>
      <input class="d-input p-find" type="search" aria-label={tr('Find a service, or type an address', 'ابحث عن خدمة أو اكتب عنوانًا')} placeholder={tr('Find a service, or type an address', 'ابحث عن خدمة أو اكتب عنوانًا')} />
      <div class="d-row" role="group" aria-label={tr('Pages', 'الصفحات')}>
        <button type="button" class="d-btn" aria-pressed="true">{tr('Home', 'المنزل')}</button><button type="button" class="d-btn" aria-pressed="false">{tr('Work', 'العمل')}</button>
        <span class="d-sub">{tr('1 of 9 services is down.', 'خدمة واحدة من 9 متوقفة.')}</span>
      </div>
      {@render board()}
    </div>
    {#if screen.endsWith('why')}
      <aside class="d-drawer" aria-label={tr('Why can’t I open Photos?', 'لماذا لا تفتح «الصور»؟')}>
        <h1>{tr('Why can’t I open Photos?', 'لماذا لا تفتح «الصور»؟')}</h1>
        <div class="d-danger"><strong>{tr('Its container is stopped.', 'الحاوية التي تشغّلها متوقفة.')}</strong></div>
        <section><h2>{tr('What Hearth saw', 'ما رصده Hearth')}</h2>
          <dl class="d-dl">
            <dt>{tr('Container', 'الحاوية')}</dt><dd class="mono">photos_server</dd>
            <dt>{tr('Stopped', 'توقفت')}</dt><dd>{tr('today at 09:12, exit code 137', 'اليوم 09:12، رمز الخروج 137')}</dd>
            <dt>{tr('Address', 'العنوان')}</dt><dd class="mono">http://127.0.0.1:2283</dd>
            <dt>{tr('Same host', 'المضيف نفسه')}</dt><dd>{tr('4 other services answer', 'أربع خدمات أخرى تعمل')}</dd>
          </dl>
        </section>
        <div class="d-row"><button type="button" class="d-btn primary">{tr('Start the container', 'تشغيل الحاوية')}</button><button type="button" class="d-btn">{tr('Check again', 'إعادة الفحص')}</button><button type="button" class="d-btn">{tr('Copy as text', 'نسخ كنص')}</button></div>
        <p class="d-sub">{tr('Checked in order: network, name, host, container, port, firewall, certificate, answer.', 'ترتيب الفحص: الشبكة، الاسم، المضيف، الحاوية، المنفذ، الجدار الناري، الشهادة، الرد.')}</p>
      </aside>
    {/if}
  </div>
{:else if screen === 'plus-launcher-edit'}
  <div class="d-page">
    <div class="d-head"><h1>{tr('Arrange the Launcher', 'ترتيب بوابة التطبيقات')}</h1>
      <div class="d-row"><button type="button" class="d-btn">{tr('Undo', 'تراجع')}</button><button type="button" class="d-btn">{tr('Cancel', 'إلغاء')}</button><button type="button" class="d-btn primary">{tr('Done', 'تم')}</button></div>
    </div>
    <p class="d-sub">{tr('Drag a tile, or press Space on it and move it with the arrow keys.', 'اسحب البلاطة، أو اضغط المسافة عليها وحرّكها بالأسهم.')}</p>
    <div class="d-row">
      <label>{tr('Sort', 'الفرز')} <select class="d-input"><option>{tr('By hand', 'يدوي')}</option><option>{tr('Name', 'الاسم')}</option><option>{tr('Most used', 'الأكثر استخدامًا')}</option></select></label>
      <label>{tr('Tile size', 'حجم البلاطة')} <select class="d-input"><option>{tr('Card', 'بطاقة')}</option><option>{tr('Compact', 'صغيرة')}</option><option>{tr('Icon only', 'أيقونة فقط')}</option></select></label>
      <label>{tr('Columns', 'الأعمدة')} <input class="d-input" type="number" value="3" min="1" max="8" /></label>
    </div>
    {@render board(true)}
  </div>
{:else if screen === 'plus-launcher-add'}
  <div class="d-page p-dialog">
    <section class="d-card">
      <h1>{tr('Add a service', 'إضافة خدمة')}</h1>
      <label class="p-field">{tr('Address', 'العنوان')}<input class="d-input mono" value="192.168.1.20:3000" /></label>
      <p class="d-ok">● {tr('It answers over http. Hearth filled in the rest.', 'الخدمة ترد عبر http، وأكمل Hearth بقية البيانات.')}</p>
      <div class="d-grid">
        <label class="p-field">{tr('Name', 'الاسم')}<input class="d-input" value="Recipes" /></label>
        <label class="p-field">{tr('Host', 'المضيف')}<select class="d-input"><option>{tr('NAS (new)', '‏NAS (جديد)')}</option></select></label>
        <label class="p-field">{tr('Group', 'المجموعة')}<select class="d-input"><option>{tr('Everyday', 'يومي')}</option></select></label>
        <label class="p-field">{tr('Open in', 'فتح في')}<select class="d-input"><option>{tr('New tab', 'تبويب جديد')}</option></select></label>
      </div>
      <div class="d-row"><button type="button" class="d-btn primary">{tr('Save', 'حفظ')}</button><button type="button" class="d-btn">{tr('Cancel', 'إلغاء')}</button></div>
    </section>
    <section class="d-card"><h2>{tr('What else runs on this address?', 'ماذا يعمل أيضًا على هذا العنوان؟')}</h2>
      <p class="d-sub">{tr('Tries 60 common ports on this one host. Nothing is added unless you tick it.', 'يجرّب 60 منفذًا شائعًا على هذا المضيف وحده، ولا يُضاف شيء إلا ما تختاره.')}</p>
      <div class="d-row"><button type="button" class="d-btn">{tr('Look', 'بحث')}</button></div>
    </section>
  </div>
{:else if screen === 'plus-launcher-settings'}
  <div class="d-page">
    <div class="d-head"><h1>{tr('Launcher settings', 'إعدادات بوابة التطبيقات')}</h1><button type="button" class="d-btn primary">{tr('Add service', 'إضافة خدمة')}</button></div>
    <section class="d-card"><h2>{tr('Hosts', 'المضيفون')}</h2>
      <table class="d-table"><thead><tr><th>{tr('Host', 'المضيف')}</th><th>{tr('Addresses, in the order they are tried', 'العناوين بترتيب تجربتها')}</th><th>{tr('Services', 'الخدمات')}</th><th><span class="visually-hidden">{tr('Actions', 'إجراءات')}</span></th></tr></thead>
        <tbody>{#each hosts as h (h.en)}<tr><td><strong>{tr(h.en, h.ar)}</strong></td><td class="mono">{h.addr}</td><td>{h.n}</td><td><button type="button" class="d-btn">{tr('Edit', 'تعديل')}</button></td></tr>{/each}</tbody></table>
      <p class="d-sub">{tr('Change an address here and every service on that host follows.', 'غيّر العنوان هنا فتتبعه كل خدمات ذلك المضيف.')}</p>
    </section>
    <div class="d-grid">
      <section class="d-card"><h2>{tr('Bring services in', 'استيراد الخدمات')}</h2><p class="d-sub">{tr('From Homepage, Dashy, Homer, Heimdall or your browser’s bookmarks.', 'من Homepage أو Dashy أو Homer أو Heimdall أو إشارات المتصفح.')}</p><button type="button" class="d-btn">{tr('Choose files', 'اختيار الملفات')}</button></section>
      <section class="d-card"><h2>{tr('Take them with you', 'خذها معك')}</h2><p class="d-sub">{tr('Keys are never in an export.', 'لا تتضمن الملفات المصدّرة أي مفاتيح.')}</p><div class="d-row"><button type="button" class="d-btn">{tr('Hearth file', 'ملف Hearth')}</button><button type="button" class="d-btn">{tr('Bookmarks', 'إشارات')}</button><button type="button" class="d-btn">{tr('One page for your phone', 'صفحة واحدة لهاتفك')}</button></div></section>
      <section class="d-card"><h2>{tr('Search the web', 'البحث في الويب')}</h2><label class="p-field">{tr('When nothing matches, use', 'إن لم توجد نتيجة، استخدم')}<select class="d-input"><option>{tr('Nothing', 'لا شيء')}</option><option>DuckDuckGo</option></select></label></section>
    </div>
  </div>
{:else}
  <div class="d-page">
    <div class="d-head"><h1>{tr('Import from Homepage', 'الاستيراد من Homepage')}</h1></div>
    <p class="d-sub">{tr('Nothing is saved yet.', 'لم يُحفظ شيء بعد.')}</p>
    <section class="d-card"><table class="d-table">
      <thead><tr><th>{tr('Add', 'إضافة')}</th><th>{tr('Name', 'الاسم')}</th><th>{tr('Address', 'العنوان')}</th><th>{tr('Note', 'ملاحظة')}</th></tr></thead>
      <tbody>{#each imported as r (r.name)}<tr><td><input type="checkbox" checked={r.ok} disabled={!r.ok} aria-label={r.name} /></td><td><strong>{r.name}</strong></td><td class="mono">{r.addr}</td><td class={r.ok ? 'd-muted' : 'd-warn'}>{tr(r.en, r.ar)}</td></tr>{/each}</tbody>
    </table></section>
    <section class="d-card"><h2>{tr('No equal here', 'لا مقابل لها هنا')}</h2><ul class="d-list"><li>{tr('Background video in settings.yaml, line 4', 'فيديو الخلفية في settings.yaml، السطر 4')}</li><li>{tr('Stock ticker in widgets.yaml, line 11', 'شريط الأسهم في widgets.yaml، السطر 11')}</li></ul></section>
    <div class="d-row"><button type="button" class="d-btn primary">{tr('Add 3 services', 'إضافة 3 خدمات')}</button><button type="button" class="d-btn">{tr('Cancel', 'إلغاء')}</button></div>
  </div>
{/if}
