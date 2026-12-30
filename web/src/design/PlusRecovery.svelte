<script lang="ts">
  import { tr } from './tr';
  import { changes, points, runs } from './plusdata';

  // Prototypes of Recovery (docs/specs/plus.md C1, C3, C4), on invented data.
  let { screen }: { screen: string } = $props();
  const tabs = [
    ['plus-points', tr('Restore points', 'نقاط الاستعادة')],
    ['plus-backups', tr('Backups', 'النسخ الاحتياطية')],
    ['plus-config', tr('Config history', 'سجل الإعدادات')],
  ] as const;
</script>

{#snippet head()}
  <div class="d-head"><h1>{tr('Recovery', 'الاستعادة')}</h1></div>
  <section class="d-card p-headline">
    <h2>{tr('If this machine broke now, what could you get back?', 'لو تعطّل هذا الجهاز الآن، ما الذي يمكنك استعادته؟')}</h2>
    <div class="d-grid">
      <div><strong class="d-ok">● {tr('The system', 'النظام')}</strong><p class="d-sub">{tr('As it was yesterday at 18:04', 'كما كان أمس الساعة 18:04')}</p></div>
      <div><strong class="d-ok">● {tr('Your files', 'ملفاتك')}</strong><p class="d-sub">{tr('Last proven restore: 2 days ago', 'آخر استعادة مُثبتة: قبل يومين')}</p></div>
      <div><strong class="d-warn">◐ {tr('Your settings', 'إعداداتك')}</strong><p class="d-sub">{tr('3 files changed since then', 'تغيّرت 3 ملفات منذ ذلك الحين')}</p></div>
    </div>
  </section>
  <div class="d-row" role="group" aria-label={tr('Recovery', 'الاستعادة')}>{#each tabs as [id, label] (id)}<button type="button" class="d-btn" aria-pressed={id === screen}>{label}</button>{/each}</div>
{/snippet}

<div class="d-page">
  {#if screen === 'plus-points'}
    {@render head()}
    <section class="d-card"><div class="d-head"><h2>{tr('Restore points', 'نقاط الاستعادة')}</h2><div class="d-row"><button type="button" class="d-btn">{tr('Rescue card', 'بطاقة الإنقاذ')}</button><button type="button" class="d-btn primary">{tr('Make a point now', 'إنشاء نقطة الآن')}</button></div></div>
      <table class="d-table"><thead><tr><th>{tr('Made', 'أُنشئت')}</th><th>{tr('Why', 'السبب')}</th><th>{tr('Level', 'المستوى')}</th><th>{tr('Size', 'الحجم')}</th><th>{tr('After it', 'الحالة بعدها')}</th><th><span class="visually-hidden">{tr('Actions', 'إجراءات')}</span></th></tr></thead>
        <tbody>{#each points as p (p.when)}<tr><td class="mono">{p.when}</td><td>{tr(p.en, p.ar)}{#if p.pin} <span class="d-chip">{tr('Kept', 'محفوظة')}</span>{/if}</td><td>{p.full ? tr('Full', 'كاملة') : tr('Light', 'خفيفة')}</td><td class="mono">{p.size}</td><td class={p.ok ? 'd-ok' : 'd-crit'}>{p.ok ? tr('● Healthy', '● سليمة') : tr('▲ 2 services stopped', '▲ توقفت خدمتان')}</td><td><button type="button" class="d-btn">{tr('Roll back', 'رجوع إليها')}</button></td></tr>{/each}</tbody></table>
      <p class="d-sub">{tr('Stored in /home/hearth-restore, 9.5 GB of 40 GB allowed. Your own files are not in restore points.', 'محفوظة في ‎/home/hearth-restore، ‏9.5 GB من أصل 40 GB مسموحة. ملفاتك الشخصية ليست ضمن نقاط الاستعادة.')}</p>
    </section>
  {:else if screen === 'plus-ready'}
    <div class="d-head"><h1>{tr('Before the first full point', 'قبل أول نقطة كاملة')}</h1></div>
    <section class="d-card"><dl class="d-dl">
      <dt>{tr('Made by', 'الأداة')}</dt><dd>{tr('Timeshift, because the system disk is ext4', '‏Timeshift، لأن قرص النظام ext4')}</dd>
      <dt>{tr('Stored on', 'مكان الحفظ')}</dt><dd>{tr('/home, a disk of its own', '‏/home، وهو قرص مستقل')}</dd>
      <dt>{tr('First point', 'النقطة الأولى')}</dt><dd class="mono">~ 9.4 GB</dd>
      <dt>{tr('Later points', 'النقاط التالية')}</dt><dd class="mono">~ 0.6 GB</dd>
      <dt>{tr('Free after it', 'المتاح بعدها')}</dt><dd class="mono">181 GB</dd>
    </dl></section>
    <section class="d-card"><h2>{tr('Folders that come from another disk', 'مجلدات مصدرها قرص آخر')}</h2><table class="d-table"><tbody>
      <tr><td><label><input type="checkbox" checked /> <span class="mono">/opt</span></label></td><td class="mono">1.1 GB</td><td class="d-muted">{tr('Programs. Include it.', 'برامج، ويُنصح بتضمينه.')}</td></tr>
      <tr><td><label><input type="checkbox" /> <span class="mono">/var/lib/flatpak</span></label></td><td class="mono">14 GB</td><td class="d-muted">{tr('Can be downloaded again. Leave it out.', 'يمكن تنزيله من جديد، ويُنصح باستبعاده.')}</td></tr>
    </tbody></table></section>
    <div class="d-danger">▲ {tr('Docker is installed. Its data stays out of the point and is never restored. Timeshift’s makers say: “Docker and containerized systems are not supported.”', '‏Docker مثبّت، وتبقى بياناته خارج النقطة ولا تُستعاد أبدًا. يقول مطورو Timeshift إن أنظمة Docker والحاويات غير مدعومة.')}</div>
    <div class="d-row"><button type="button" class="d-btn primary">{tr('Make the first point', 'إنشاء النقطة الأولى')}</button></div>
  {:else if screen === 'plus-rollback'}
    <div class="d-head"><h1>{tr('Roll back to 2026-12-22 18:04', 'الرجوع إلى 2026-12-22 18:04')}</h1></div>
    <div class="d-grid">
      <section class="d-card"><h2>{tr('Goes back: 12 packages', 'تعود: 12 حزمة')}</h2><ul class="d-list"><li><span class="mono">nginx 1.28.0 → 1.26.3</span></li><li><span class="mono">curl 8.15 → 8.14</span></li><li class="d-muted">{tr('and 10 more', 'و10 أخرى')}</li></ul></section>
      <section class="d-card"><h2>{tr('Is removed: 1', 'تُزال: 1')}</h2><ul class="d-list"><li class="mono">libexample2</li></ul></section>
      <section class="d-card"><h2>{tr('Stays as it is: 2', 'تبقى كما هي: 2')}</h2><ul class="d-list"><li><span class="mono">libc6</span> · {tr('going back would break programs', 'الرجوع عنها يعطّل البرامج')}</li><li><span class="mono">postgresql-17</span> · {tr('its data may have a newer format', 'قد تكون بياناتها بصيغة أحدث')}</li></ul></section>
    </div>
    <p class="d-sub">{tr('A light point of today is made first, so you can come back.', 'تُنشأ أولًا نقطة خفيفة لوضع اليوم، حتى يمكنك العودة إليه.')}</p>
    <div class="d-row"><label>{tr('Type roll back to continue', 'اكتب roll back للمتابعة')} <input class="d-input" /></label><button type="button" class="d-btn danger" disabled>{tr('Roll back', 'رجوع')}</button></div>
  {:else if screen === 'plus-rescue'}
    <div class="d-head"><h1>{tr('Rescue card for this machine', 'بطاقة إنقاذ هذا الجهاز')}</h1><button type="button" class="d-btn">{tr('Print or save', 'طباعة أو حفظ')}</button></div>
    <section class="d-card"><h2>{tr('The desktop does not start', 'سطح المكتب لا يعمل')}</h2><ol class="d-list"><li>{tr('Press Ctrl+Alt+F3 and sign in.', 'اضغط Ctrl+Alt+F3 وسجّل الدخول.')}</li><li>{tr('Type this and press Enter:', 'اكتب هذا ثم اضغط Enter:')}<pre class="d-pre">sudo hearth-rescue</pre></li><li>{tr('Choose a point by its number.', 'اختر نقطة برقمها.')}</li></ol></section>
    <section class="d-card"><h2>{tr('The machine does not start at all', 'الجهاز لا يقلع إطلاقًا')}</h2><ol class="d-list"><li>{tr('Hold Shift while it starts, until the boot menu shows.', 'اضغط Shift مطولًا أثناء الإقلاع حتى تظهر قائمة الإقلاع.')}</li><li>{tr('Choose “Advanced options”, then a line that ends in “recovery mode”.', 'اختر Advanced options ثم سطرًا ينتهي بعبارة recovery mode.')}</li><li>{tr('Type your root password, then:', 'اكتب كلمة مرور الجذر، ثم:')}<pre class="d-pre">hearth-rescue</pre></li></ol></section>
  {:else if screen === 'plus-backups'}
    {@render head()}
    <section class="d-card"><div class="d-head"><h2>{tr('Last proven restore: 2 days ago', 'آخر استعادة مُثبتة: قبل يومين')}</h2><div class="d-row"><button type="button" class="d-btn">{tr('Test a restore now', 'اختبار استعادة الآن')}</button><button type="button" class="d-btn primary">{tr('Back up now', 'نسخ الآن')}</button></div></div>
      <p class="d-sub">{tr('24 files came back from the disk and were identical. 38% of the stored data has been read again this month.', 'استُعيد 24 ملفًا من القرص وكانت مطابقة. أُعيدت قراءة 38% من البيانات المخزنة هذا الشهر.')}</p>
      <table class="d-table"><thead><tr><th>{tr('Run', 'النسخة')}</th><th>{tr('Changed files', 'ملفات تغيّرت')}</th><th>{tr('Added', 'أُضيف')}</th><th>{tr('Result', 'النتيجة')}</th></tr></thead><tbody>{#each runs as r (r.when)}<tr><td class="mono">{r.when}</td><td>{r.files}</td><td class="mono">{r.size}</td><td class={r.ok ? 'd-ok' : 'd-crit'}>{r.ok ? tr('● Saved', '● حُفظت') : tr('▲ The disk was not plugged in', '▲ لم يكن القرص موصولًا')}</td></tr>{/each}</tbody></table>
    </section>
    <div class="d-danger">▲ {tr('Your recovery kit was saved only in Documents, which is inside this backup. Print it or keep it somewhere else.', 'حفظتَ عدّة الاستعادة في «المستندات» فقط، وهي داخل هذه النسخة. اطبعها أو احفظها في مكان آخر.')}</div>
  {:else if screen === 'plus-backup-setup'}
    <div class="d-head"><h1>{tr('Set up a backup', 'إعداد نسخة احتياطية')}</h1></div>
    <div class="d-grid">
      <section class="d-card"><h2>{tr('What', 'ماذا')}</h2><ul class="d-list"><li><label><input type="checkbox" checked /> {tr('Documents', 'المستندات')} <span class="mono">8.2 GB</span></label></li><li><label><input type="checkbox" checked /> {tr('Pictures', 'الصور')} <span class="mono">41 GB</span></label></li><li><label><input type="checkbox" checked /> <span class="mono">projects 6.1 GB</span></label></li></ul><p class="d-sub">{tr('Left out: 57 GB of caches and files that can be downloaded again.', 'مستبعد: 57 GB من الملفات المؤقتة وما يمكن تنزيله من جديد.')}</p></section>
      <section class="d-card"><h2>{tr('Where', 'أين')}</h2><label class="p-field">{tr('Kind', 'النوع')}<select class="d-input"><option>{tr('Removable disk', 'قرص خارجي')}</option></select></label><p class="d-ok">● {tr('Blue disk, 1.4 TB free, another physical disk', 'القرص الأزرق، 1.4 TB متاحة، قرص مادي آخر')}</p></section>
      <section class="d-card"><h2>{tr('When', 'متى')}</h2><label><input type="radio" name="w" checked /> {tr('Every day', 'كل يوم')}</label><br /><label><input type="radio" name="w" /> {tr('When the disk is plugged in', 'عند توصيل القرص')}</label><br /><label><input type="radio" name="w" /> {tr('Only when I ask', 'عندما أطلب فقط')}</label></section>
      <section class="d-card"><h2>{tr('Recovery kit', 'عدّة الاستعادة')}</h2><p class="d-sub">{tr('Without the password nobody can open the backup, not even you.', 'بدون كلمة المرور لا يستطيع أحد فتح النسخة، ولا حتى أنت.')}</p><button type="button" class="d-btn">{tr('Save the kit', 'حفظ العدّة')}</button><label class="p-field">{tr('Type the last 6 characters of the password', 'اكتب آخر 6 خانات من كلمة المرور')}<input class="d-input mono" /></label></section>
    </div>
    <div class="d-row"><button type="button" class="d-btn primary" disabled>{tr('Start the first backup', 'بدء أول نسخة')}</button></div>
  {:else if screen === 'plus-backup-browse'}
    <div class="d-head"><h1>{tr('Restore files', 'استعادة ملفات')}</h1><label>{tr('Run', 'النسخة')} <select class="d-input mono"><option>2026-12-23 02:10</option></select></label></div>
    <input class="d-input p-find" type="search" placeholder={tr('Find a file in every run', 'ابحث عن ملف في كل النسخ')} aria-label={tr('Find a file in every run', 'ابحث عن ملف في كل النسخ')} />
    <section class="d-card"><p class="mono d-sub">Documents / letters</p><table class="d-table"><thead><tr><th>{tr('Name', 'الاسم')}</th><th>{tr('Size', 'الحجم')}</th><th>{tr('Versions', 'الإصدارات')}</th></tr></thead><tbody><tr><td><label><input type="checkbox" checked /> <span class="mono">draft.odt</span></label></td><td class="mono">48 KB</td><td>7</td></tr><tr><td><label><input type="checkbox" /> <span class="mono">scan.pdf</span></label></td><td class="mono">2.1 MB</td><td>1</td></tr></tbody></table></section>
    <div class="d-row"><button type="button" class="d-btn primary">{tr('Restore 1 file to a new folder', 'استعادة ملف واحد إلى مجلد جديد')}</button><button type="button" class="d-btn danger">{tr('Put it back in place', 'إعادته إلى مكانه')}</button></div>
  {:else}
    {@render head()}
    <div class="d-row"><input class="d-input p-find" type="search" placeholder={tr('When did this line appear?', 'متى ظهر هذا السطر؟')} aria-label={tr('When did this line appear?', 'متى ظهر هذا السطر؟')} /><button type="button" class="d-btn">{tr('Your changes to this system: 11', 'تغييراتك على هذا النظام: 11')}</button><button type="button" class="d-btn">{tr('Waiting merges: 1', 'دمج معلّق: 1')}</button></div>
    <div class="d-grid">
      <section class="d-card"><h2>{tr('Yesterday', 'أمس')}</h2><ul class="d-list">{#each changes as c (c.when)}<li><strong>{tr(c.en, c.ar)}</strong> <span class="mono d-muted">{c.when}</span><br />{#each c.files as f (f)}<span class="mono">{f}</span>{#if f === '/etc/shadow'} <span class="d-chip">{tr('Content not kept', 'المحتوى غير محفوظ')}</span>{/if}<br />{/each}</li>{/each}</ul></section>
      <section class="d-card"><div class="d-head"><h2 class="mono">/etc/fstab</h2><button type="button" class="d-btn">{tr('Undo this change', 'التراجع عن التغيير')}</button></div>
        <!-- svelte-ignore a11y_no_noninteractive_tabindex (it scrolls, so the keyboard must reach it) -->
        <pre class="d-pre" tabindex="0"> LABEL=root  /      ext4  errors=remount-ro  0 1
<span class="d-crit">-LABEL=home  /home  ext4  defaults  0 2</span>
<span class="d-ok">+LABEL=home  /home  ext4  defaults,noatime  0 2</span>
<span class="d-muted"> [masked: this line may hold a secret]</span></pre>
        <p class="d-sub">{tr('Checked with findmnt before it goes live.', 'يُفحص بأداة findmnt قبل اعتماده.')}</p></section>
    </div>
  {/if}
</div>
