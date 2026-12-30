<script lang="ts">
  import { clients, devices, updates } from './plusdata';
  import { iso, tr } from './tr';

  // Prototypes of the other features (docs/specs/plus.md C2, C5, C6, C7).
  let { screen }: { screen: string } = $props();
  const rights = [
    { en: 'Files', ar: 'الملفات', rows: [['Read and change everything in your home', 'قراءة كل ما في مجلدك وتغييره', 'the app itself', 'التطبيق نفسه', true]] },
    { en: 'Camera and microphone', ar: 'الكاميرا والميكروفون', rows: [['Camera, through “all devices”', 'الكاميرا، عبر «كل الأجهزة»', 'the app itself', 'التطبيق نفسه', true], ['Microphone, with the sound', 'الميكروفون، مع الصوت', 'you allowed it', 'أنت سمحت به', false]] },
    { en: 'Network', ar: 'الشبكة', rows: [['The internet and your home network', 'الإنترنت وشبكة منزلك', 'the app itself', 'التطبيق نفسه', true]] },
  ] as const;
</script>

<div class="d-page">
  {#if screen === 'plus-updates'}
    <div class="d-head"><h1>{tr('Updates', 'التحديثات')}</h1><button type="button" class="d-btn primary">{tr('Update 13 packages', 'تحديث 13 حزمة')}</button></div>
    <p>{tr('16 updates: 4 security, 2 that restart a service, 1 that needs a reboot, 1 major version jump.', '‏16 تحديثًا: 4 أمنية، و2 يعيدان تشغيل خدمة، وواحد يحتاج إعادة إقلاع، وواحد يقفز إصدارًا رئيسيًا.')}</p>
    <div class="d-danger">▲ {tr('The security source is missing. No security fixes arrive.', 'مصدر التحديثات الأمنية غير موجود، فلا تصلك أي إصلاحات أمنية.')} <span class="mono">/etc/apt/sources.list.d/debian.sources</span></div>
    <section class="d-card"><table class="d-table"><thead><tr><th>{tr('Package', 'الحزمة')}</th><th>{tr('You have', 'لديك')}</th><th>{tr('Newest', 'الأحدث')}</th><th>{tr('Why?', 'لماذا؟')}</th><th><span class="visually-hidden">{tr('Actions', 'إجراءات')}</span></th></tr></thead>
      <tbody>{#each updates as u (u.name)}<tr><td><strong class="mono">{u.name}</strong></td><td class="mono">{u.now}</td><td class="mono">{u.next}</td><td class={u.tone}>{tr(u.en, u.ar)}</td><td><span class="d-row">{#if u.fix}<button type="button" class="d-btn">{tr(u.fix[0], u.fix[1])}</button>{/if}{#if u.next !== '—'}<button type="button" class="d-btn">{tr('What is new', 'ما الجديد')}</button>{/if}</span></td></tr>{/each}</tbody></table></section>
    <section class="d-card"><h2>{tr('What is new in firefox-esr 140.6', 'ما الجديد في firefox-esr 140.6')}</h2><pre class="d-pre">firefox-esr (140.6.0esr-1~deb13u1) trixie-security; urgency=high
  * New upstream release.
  * Fixes for <mark>CVE-2026-00001</mark>, <mark>CVE-2026-00002</mark></pre></section>
  {:else if screen === 'plus-update-run'}
    <div class="d-page p-dialog"><section class="d-card"><h1>{tr('Update 13 packages', 'تحديث 13 حزمة')}</h1>
      <ol class="p-steps">
        <li class="d-ok">● {tr('Lists refreshed', 'حُدّثت القوائم')}</li><li class="d-ok">● {tr('Tried without changing anything', 'جُرّبت دون تغيير أي شيء')}</li>
        <li class="d-ok">● {tr('Restore point made. 13 old versions saved, 0 not saved', 'أُنشئت نقطة استعادة، وحُفظ 13 إصدارًا قديمًا ولم يفت أي إصدار')}</li>
        <li><strong>◐ {tr('Downloading, 84 of 212 MB', 'التنزيل، 84 من 212 MB')}</strong><progress max="212" value="84" aria-label={tr('Download', 'التنزيل')}></progress></li>
        <li class="d-muted">○ {tr('Install', 'التثبيت')}</li><li class="d-muted">○ {tr('Check that everything still works', 'التحقق من أن كل شيء ما زال يعمل')}</li>
      </ol><p class="d-sub">{tr('You can close this page. The update goes on.', 'يمكنك إغلاق الصفحة، ويستمر التحديث.')}</p></section></div>
  {:else if screen === 'plus-flatpak'}
    <div class="d-head"><h1>{tr('Video Editor', 'محرر الفيديو')}</h1><button type="button" class="d-btn">{tr('Back to the app’s defaults', 'العودة إلى افتراضي التطبيق')}</button></div>
    <p class="d-warn">◐ {tr('Can read all your files', 'يستطيع قراءة كل ملفاتك')}</p>
    {#each rights as g (g.en)}<section class="d-card"><h2>{tr(g.en, g.ar)}</h2><table class="d-table"><tbody>{#each g.rows as r (r[0])}<tr><td>{tr(r[0], r[1])}</td><td class="d-muted">{tr('From:', 'المصدر:')} {tr(r[2], r[3])}</td><td><label><input type="checkbox" role="switch" checked={r[4]} aria-label={tr(r[0], r[1])} /> {r[4] ? tr('On', 'مسموح') : tr('Off', 'ممنوع')}</label></td></tr>{/each}</tbody></table></section>{/each}
    <p class="d-sub">{tr('A change counts after the app restarts.', 'يسري التغيير بعد إعادة تشغيل التطبيق.')}</p>
  {:else if screen === 'plus-who'}
    <div class="d-head"><h1>{tr('Who can reach what', 'من يصل إلى ماذا')}</h1></div>
    <div class="d-row" role="group" aria-label={tr('Right', 'الصلاحية')}>{#each [['Camera', 'الكاميرا'], ['Microphone', 'الميكروفون'], ['My files', 'ملفاتي'], ['SSH keys', 'مفاتيح SSH'], ['Location', 'الموقع'], ['Network', 'الشبكة']] as [e, a], i (e)}<button type="button" class="d-btn" aria-pressed={i === 0}>{tr(e ?? '', a ?? '')}</button>{/each}</div>
    <section class="d-card"><h2>{tr('3 apps can reach the camera', '‏3 تطبيقات تصل إلى الكاميرا')}</h2><table class="d-table"><tbody><tr><td><strong>{tr('Video calls', 'مكالمات الفيديو')}</strong></td><td>{tr('You allowed it in a dialog', 'سمحت به في نافذة سؤال')}</td></tr><tr><td><strong>{tr('Video Editor', 'محرر الفيديو')}</strong></td><td class="d-warn">◐ {tr('Through a side door: “all devices” includes the camera', 'من باب جانبي: «كل الأجهزة» تشمل الكاميرا')}</td></tr><tr><td><strong>{tr('Code editor', 'محرر الشيفرة')}</strong></td><td class="d-crit">▲ {tr('Not really sandboxed: it can start programs outside', 'غير معزول فعلًا: يستطيع تشغيل برامج خارج العزل')}</td></tr></tbody></table></section>
    <section class="d-card"><h2>{tr('Not limited by anything here', 'لا يقيّدها شيء هنا')}</h2><p class="d-sub">{tr('48 programs that are not Flatpaks can reach whatever you can.', '‏48 برنامجًا ليست من Flatpak، وتصل إلى كل ما تصل إليه أنت.')}</p></section>
  {:else if screen === 'plus-sharing'}
    <div class="d-head"><h1>{tr('Sharing', 'المشاركة')}</h1><button type="button" class="d-btn primary">{tr('Share a folder', 'مشاركة مجلد')}</button></div>
    <p class="d-ok">● {tr('Samba is running. The old and unsafe SMB1 is off.', '‏Samba يعمل، وSMB1 القديم غير الآمن معطّل.')}</p>
    <section class="d-card"><table class="d-table"><thead><tr><th>{tr('Share', 'المشاركة')}</th><th>{tr('Folder', 'المجلد')}</th><th>{tr('Who', 'من')}</th><th>{tr('From', 'المصدر')}</th></tr></thead><tbody><tr><td><strong>films</strong></td><td class="mono">/home/sam/Films</td><td>{tr('sam: read and write', '‏sam: قراءة وكتابة')}</td><td><button type="button" class="d-btn">{tr('Stop sharing', 'إيقاف المشاركة')}</button></td></tr><tr><td><strong>print$</strong></td><td class="mono">/var/lib/samba/printers</td><td>{tr('everyone signed in: read', 'كل مستخدم مسجّل: قراءة')}</td><td class="d-muted">smb.conf</td></tr></tbody></table></section>
    <section class="d-card"><h2>{tr('Open films from another device', 'فتح films من جهاز آخر')}</h2><dl class="d-dl"><dt>Windows</dt><dd class="mono">\\192.168.1.5\films</dd><dt>macOS, Linux</dt><dd class="mono">smb://192.168.1.5/films</dd></dl><p class="d-ok">● {tr('Tested: Hearth signed in and read the folder.', 'مُختبرة: سجّل Hearth الدخول وقرأ المجلد.')}</p></section>
  {:else if screen === 'plus-tailscale'}
    <div class="d-head"><h1>Tailscale</h1></div>
    <p class="d-ok">● {tr('Connected as desk,', 'متصل باسم desk،')} <span class="mono">100.64.0.5</span> <button type="button" class="d-btn">{tr('Copy', 'نسخ')}</button></p>
    <div class="d-danger">▲ {tr('Port 8443 is open to the whole internet through Funnel.', 'المنفذ 8443 مفتوح للإنترنت كله عبر Funnel.')}<pre class="d-pre">tailscale funnel reset</pre></div>
    <p class="d-warn">◐ {tr('The key of this machine runs out in 5 days.', 'ينتهي مفتاح هذا الجهاز خلال 5 أيام.')}</p>
    <section class="d-card"><table class="d-table"><thead><tr><th>{tr('Device', 'الجهاز')}</th><th>{tr('Address', 'العنوان')}</th><th>{tr('State', 'الحالة')}</th></tr></thead><tbody>{#each devices as d (d.ip)}<tr><td><strong>{d.name}</strong></td><td class="mono">{d.ip}</td><td class={d.tone}>{tr(d.en, d.ar)}</td></tr>{/each}</tbody></table></section>
    <p class="d-sub">{tr('Hearth only reads here. To change something, copy the command.', 'يقرأ Hearth فقط هنا. لتغيير شيء، انسخ الأمر.')}</p>
  {:else}
    <div class="d-head"><h1>{tr('AI access', 'وصول الذكاء الاصطناعي')}</h1><div class="d-row"><button type="button" class="d-btn danger">{tr('Pause all', 'إيقاف الكل مؤقتًا')}</button><button type="button" class="d-btn primary">{tr('Connect a client', 'توصيل برنامج')}</button></div></div>
    <p class="d-sub">{tr('An AI client can read what you choose here. None can change anything.', 'يستطيع برنامج الذكاء الاصطناعي قراءة ما تختاره هنا، ولا يستطيع تغيير أي شيء.')}</p>
    <section class="d-card"><table class="d-table"><thead><tr><th>{tr('Client', 'البرنامج')}</th><th>{tr('What it reads', 'ما يقرؤه')}</th><th>{tr('Last used', 'آخر استخدام')}</th><th>{tr('Until', 'حتى')}</th><th><span class="visually-hidden">{tr('Actions', 'إجراءات')}</span></th></tr></thead><tbody>{#each clients as c (c.name)}<tr><td><strong>{c.name}</strong></td><td class={c.leaves ? 'd-warn' : 'd-ok'}>{c.leaves ? tr('▲ goes to a company; names and addresses are replaced', '▲ يذهب إلى شركة، وتُستبدل الأسماء والعناوين') : tr('● stays on this machine', '● يبقى على هذا الجهاز')}</td><td class="mono">{c.used}</td><td class="mono">{c.exp}</td><td><button type="button" class="d-btn danger">{tr('Revoke', 'سحب الوصول')}</button></td></tr>{/each}</tbody></table></section>
    <section class="d-card"><h2>{tr('What was sent in the last hour', 'ما أُرسل خلال الساعة الأخيرة')}</h2><table class="d-table"><tbody><tr><td class="mono">09:41</td><td>Claude Code</td><td class="mono">read_journal</td><td class="mono">4.1 KB</td><td><button type="button" class="d-btn">{tr('Show', 'عرض')}</button></td></tr></tbody></table></section>
    <section class="d-card"><h2>{tr(`Add to ${iso('Claude Code')}`, `الإضافة إلى ${iso('Claude Code')}`)}</h2><pre class="d-pre">claude mcp add --transport stdio hearth -- hearth mcp</pre><div class="d-row"><button type="button" class="d-btn">{tr('Copy', 'نسخ')}</button><button type="button" class="d-btn">{tr('Test connection', 'اختبار الاتصال')}</button></div></section>
  {/if}
</div>
