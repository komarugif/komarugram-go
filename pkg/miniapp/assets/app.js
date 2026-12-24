const app = window.Telegram.WebApp;
const $ = (id) => document.getElementById(id);
const log = (line) => { $('log').textContent = line + '\n' + $('log').textContent; };

// The page has no script of its own: in the client's page, in a browser, the
// policy the server sends lets none run.
for (const [id, act] of Object.entries({
  'show-mainbutton': () => app.MainButton.setText('Pay 10 ⭐').show(),
  'haptic': () => app.HapticFeedback.impactOccurred('medium'),
  'show-secondarybutton': () => app.SecondaryButton.setParams({text: 'Cancel', position: 'left'}).show(),
  'fullscreen': () => app.isFullscreen ? app.exitFullscreen() : app.requestFullscreen(),
  'popup': () => app.showPopup({title: 'Pay', message: 'Send 10 ⭐ for the forecast?', buttons: [
    {id: 'pay', type: 'default', text: 'Pay'}, {id: 'never', type: 'destructive', text: 'Never'}, {type: 'cancel'}]}, id => log('popup → ' + JSON.stringify(id))),
  'cloud': () => cloud(),
  'colors': () => { app.setHeaderColor('#2e7d32'); app.setBackgroundColor('#1b5e20'); app.setBottomBarColor('#2e7d32'); },
  'clipboard': () => app.readTextFromClipboard(text => log('clipboard → ' + JSON.stringify(text))),
  'write': () => app.requestWriteAccess(ok => log('write access → ' + ok)),
  'phone': () => app.requestContact((ok, e) => log('phone → ' + ok + ' ' + (e?.responseUnsafe?.contact?.phone_number ?? ''))),
  'open-link': () => app.openLink('https://telegram.org/'),
  'open-chat': () => app.openTelegramLink('https://t.me/telegram'),
  'senddata': () => app.sendData(JSON.stringify({from: 'mini app', at: Date.now()})),
  'log-in-with-telegram': () => oauthLogin(),
  'close': () => app.close(),
  'search-here': () => app.switchInlineQuery('Paris'),
  'choose-group': () => app.switchInlineQuery('London', ['groups']),
  'share-forecast': () => app.shareMessage('forecast', ok => log(ok ? 'Message sent' : 'Message not sent')),
})) $(id).onclick = act;
// Only the login of a site needs what a frame of a page does not have.
$('log-in-with-telegram').hidden = !window.TelegramWebviewProxy;

$('inline-actions').hidden = !location.hash.includes('tgWebAppBotInline=1');

$('text').onchange = () => log('text → ' + $('text').value);
$('files').onchange = async () => {
  for (const f of $('files').files) {
    // Read, since a client may name a file its page cannot open.
    try { log(`file → ${f.name}, ${(await f.arrayBuffer()).byteLength} of ${f.size} bytes`); }
    catch (e) { log(`file → ${f.name}: ${e}`); }
  }
};

// What the app keeps in the cloud, a number, one more at every press.
function cloud() {
  app.CloudStorage.getItem('presses', (error, value) => {
    const next = (Number(value) || 0) + 1;
    app.CloudStorage.setItem('presses', String(next), (e) => log(`cloud: read ${error ?? JSON.stringify(value)}, wrote ${e ?? next}`));
  });
}

function refresh() {
  $('version').textContent = app.version;
  $('platform').textContent = app.platform;
  const user = app.initDataUnsafe.user;
  $('user').textContent = user ? `${user.first_name} (id ${user.id})` : '(no initData)';
  $('scheme').textContent = `${app.colorScheme} · bg ${app.themeParams.bg_color || '—'}`;
  $('viewport').textContent = `${Math.round(app.viewportHeight)}px · expanded: ${app.isExpanded}`;
}

app.onEvent('themeChanged', () => { refresh(); log('themeChanged → ' + app.colorScheme); });
app.onEvent('viewportChanged', () => { refresh(); log('viewportChanged → ' + Math.round(app.viewportHeight) + 'px'); });
app.onEvent('mainButtonClicked', () => log('mainButtonClicked'));
app.onEvent('backButtonClicked', () => log('backButtonClicked'));
app.onEvent('secondaryButtonClicked', () => log('secondaryButtonClicked'));
app.onEvent('fullscreenChanged', () => log('fullscreenChanged → ' + app.isFullscreen));
app.onEvent('fullscreenFailed', (e) => log('fullscreenFailed → ' + e.error));
app.onEvent('popupClosed', (e) => log('popupClosed'));
app.onEvent('oauthResultConfirmed', (e) => log('oauthResultConfirmed → ' + JSON.stringify(e)));
app.onEvent('oauthResultFailed', () => log('oauthResultFailed'));

// A site's login widget asks the client for the login this way: first
// whether it can, then with its link. The demo's store answers as Telegram
// would for fragment.com.
function oauthLogin() {
  TelegramWebviewProxy.postEvent('oauth_request', JSON.stringify({}));
  TelegramWebviewProxy.postEvent('oauth_request', JSON.stringify({url: 'tg://oauth?token=demo'}));
}

// A Mini App is an ordinary web application, so it stores things and expects
// them back. Whether it gets them back is what the client's profile decides.
try {
  const visits = (Number(localStorage.getItem('visits')) || 0) + 1;
  localStorage.setItem('visits', String(visits));
  $('visits').textContent = visits === 1
    ? 'first launch on this profile'
    : `launch #${visits} on this profile`;
  // Published only once the new count is stored, so a client reading it cannot
  // catch the value this launch is about to replace.
  document.body.dataset.visits = String(visits);
} catch (e) {
  $('visits').textContent = 'unavailable';
}

app.ready();
app.expand();
app.BackButton.show();
refresh();
