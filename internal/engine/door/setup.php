<?php
// Written by the panel. Changes in this file are lost.
// Tells mail programs where the mail of a domain is: Thunderbird, Outlook, Apple devices, and people who type it in.
declare(strict_types=1);

$facts = json_decode((string) @file_get_contents('{{etc}}/mail.json'), true) ?: [];
$path = strtolower((string) parse_url($_SERVER['REQUEST_URI'] ?? '/', PHP_URL_PATH));
$host = strtolower((string) ($_SERVER['HTTP_HOST'] ?? ''));
$tr = str_starts_with(strtolower((string) ($_SERVER['HTTP_ACCEPT_LANGUAGE'] ?? '')), 'tr');
$h = fn ($s) => htmlspecialchars((string) $s, ENT_QUOTES | ENT_XML1, 'UTF-8');
$t = fn (string $en, string $turkish) => $tr ? $turkish : $en;

header('X-Content-Type-Options: nosniff');
header('Cache-Control: no-store');

function text(string $key): string
{
    $v = $_GET[$key] ?? '';
    return is_string($v) ? $v : '';
}

$address = trim(text('emailaddress') ?: (text('email') ?: text('Email')));
if ($path === '/autodiscover/autodiscover.xml' && $_SERVER['REQUEST_METHOD'] === 'POST') {
    $body = (string) file_get_contents('php://input', false, null, 0, 20000);
    if (preg_match('~<EMailAddress>\s*([^<\s]+)\s*</EMailAddress>~i', $body, $m)) {
        $address = $m[1];
    }
}
if (strlen($address) > 254 || !filter_var($address, FILTER_VALIDATE_EMAIL)) {
    $address = '';
}
$address = strtolower($address);
$domain = $address !== '' ? substr($address, strrpos($address, '@') + 1) : preg_replace('~^(webmail|mail|autoconfig|autodiscover)\.~', '', $host);
$place = $facts['domains'][$domain] ?? null;
$dav = (string) parse_url((string) ($place['dav'] ?? ''), PHP_URL_HOST); // calendars and contacts, '' when there are none

function missing(): never
{
    http_response_code(404);
    header('Content-Type: text/plain; charset=utf-8');
    exit("Not found\n");
}

if ($path === '/autodiscover/autodiscover.json') {
    // Newer Outlook asks here first where the old question is answered.
    header('Content-Type: application/json');
    if (strcasecmp(text('Protocol'), 'AutodiscoverV1') === 0) {
        exit(json_encode(['Protocol' => 'AutodiscoverV1', 'Url' => 'https://' . $host . '/autodiscover/autodiscover.xml'], JSON_UNESCAPED_SLASHES));
    }
    http_response_code(404);
    exit('{"ErrorCode":"ProtocolNotSupported","ErrorMessage":"Only IMAP, POP3 and SMTP are offered."}');
}

if ($path === '/mail/config-v1.1.xml' || $path === '/.well-known/autoconfig/mail/config-v1.1.xml') {
    $place ?? missing();
    header('Content-Type: application/xml; charset=utf-8');
    $server = fn (string $tag, string $type, int $port, string $socket) => "    <$tag type=\"$type\">\n      <hostname>{$h($place['host'])}</hostname>\n      <port>$port</port>\n      <socketType>$socket</socketType>\n      <authentication>password-cleartext</authentication>\n      <username>%EMAILADDRESS%</username>\n    </$tag>\n";
    echo '<?xml version="1.0" encoding="UTF-8"?>' . "\n<clientConfig version=\"1.1\">\n  <emailProvider id=\"{$h($domain)}\">\n    <domain>{$h($domain)}</domain>\n    <displayName>{$h($domain)}</displayName>\n    <displayShortName>{$h($domain)}</displayShortName>\n",
        $server('incomingServer', 'imap', 993, 'SSL'), $server('incomingServer', 'pop3', 995, 'SSL'),
        $server('outgoingServer', 'smtp', 465, 'SSL'), $server('outgoingServer', 'smtp', 587, 'STARTTLS'),
        "  </emailProvider>\n</clientConfig>\n";
    exit;
}

if ($path === '/autodiscover/autodiscover.xml') {
    $place ?? missing();
    header('Content-Type: application/xml; charset=utf-8');
    $server = fn (string $type, int $port, string $enc) => "      <Protocol>\n        <Type>$type</Type>\n        <Server>{$h($place['host'])}</Server>\n        <Port>$port</Port>\n        <DomainRequired>off</DomainRequired>\n" . ($address !== '' ? "        <LoginName>{$h($address)}</LoginName>\n" : '') . "        <SPA>off</SPA>\n        <SSL>on</SSL>\n        <Encryption>$enc</Encryption>\n        <AuthRequired>on</AuthRequired>\n      </Protocol>\n";
    echo '<?xml version="1.0" encoding="utf-8"?>' . "\n<Autodiscover xmlns=\"http://schemas.microsoft.com/exchange/autodiscover/responseschema/2006\">\n  <Response xmlns=\"http://schemas.microsoft.com/exchange/autodiscover/outlook/responseschema/2006a\">\n    <Account>\n      <AccountType>email</AccountType>\n      <Action>settings</Action>\n",
        $server('IMAP', 993, 'SSL'), $server('POP3', 995, 'SSL'), $server('SMTP', 465, 'SSL'),
        "    </Account>\n  </Response>\n</Autodiscover>\n";
    exit;
}

if ($path === '/apple.mobileconfig') {
    if ($place === null || $address === '') {
        missing();
    }
    $uuid = function (string $what) use ($address): string {
        $x = md5($what . '|' . $address);
        return strtoupper(substr($x, 0, 8) . '-' . substr($x, 8, 4) . '-4' . substr($x, 13, 3) . '-8' . substr($x, 17, 3) . '-' . substr($x, 20, 12));
    };
    $id = implode('.', array_reverse(explode('.', $domain))) . '.mail';
    header('Content-Type: application/x-apple-aspen-config; charset=utf-8');
    header('Content-Disposition: attachment; filename="' . preg_replace('~[^a-z0-9.-]~', '-', $domain) . '.mobileconfig"');
    $rows = [
        'EmailAccountDescription' => $domain, 'EmailAccountType' => 'EmailTypeIMAP', 'EmailAddress' => $address,
        'IncomingMailServerAuthentication' => 'EmailAuthPassword', 'IncomingMailServerHostName' => $place['host'], 'IncomingMailServerPortNumber' => 993, 'IncomingMailServerUseSSL' => true, 'IncomingMailServerUsername' => $address,
        'OutgoingMailServerAuthentication' => 'EmailAuthPassword', 'OutgoingMailServerHostName' => $place['host'], 'OutgoingMailServerPortNumber' => 465, 'OutgoingMailServerUseSSL' => true, 'OutgoingMailServerUsername' => $address, 'OutgoingPasswordSameAsIncomingPassword' => true,
        'PayloadType' => 'com.apple.mail.managed', 'PayloadVersion' => 1, 'PayloadIdentifier' => $id . '.account', 'PayloadUUID' => $uuid('account'), 'PayloadDisplayName' => $address,
    ];
    $plist = function (array $rows, string $in) use ($h): string {
        $out = '';
        foreach ($rows as $k => $v) {
            $out .= "$in<key>$k</key>" . (is_bool($v) ? ($v ? '<true/>' : '<false/>') : (is_int($v) ? "<integer>$v</integer>" : "<string>{$h($v)}</string>")) . "\n";
        }
        return $out;
    };
    $parts = [$rows];
    if ($dav !== '') {
        foreach (['CalDAV' => ['caldav', $t('Calendar', 'Takvim')], 'CardDAV' => ['carddav', $t('Contacts', 'Kişiler')]] as $k => [$kind, $name]) {
            $parts[] = [
                "{$k}AccountDescription" => "$name, $address", "{$k}HostName" => $dav, "{$k}Port" => 443, "{$k}UseSSL" => true, "{$k}Username" => $address, "{$k}PrincipalURL" => "/dav/principals/$address/",
                'PayloadType' => "com.apple.$kind.account", 'PayloadVersion' => 1, 'PayloadIdentifier' => "$id.$kind", 'PayloadUUID' => $uuid($kind), 'PayloadDisplayName' => "$name, $address",
            ];
        }
    }
    echo '<?xml version="1.0" encoding="UTF-8"?>' . "\n<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">\n<plist version=\"1.0\">\n<dict>\n  <key>PayloadContent</key>\n  <array>\n",
        implode('', array_map(fn (array $rows) => "    <dict>\n" . $plist($rows, '      ') . "    </dict>\n", $parts)), "  </array>\n",
        $plist(['PayloadType' => 'Configuration', 'PayloadVersion' => 1, 'PayloadIdentifier' => $id, 'PayloadUUID' => $uuid('profile'), 'PayloadDisplayName' => $t('Mail of ', 'E-posta: ') . $address, 'PayloadDescription' => $dav !== '' ? $t('Adds this mailbox with its calendar and contacts. You type the password yourself.', 'Bu posta kutusunu takvimi ve kişileriyle ekler. Parolayı siz yazarsınız.') : $t('Adds this mailbox to Mail. You type the password yourself.', 'Bu posta kutusunu Mail uygulamasına ekler. Parolayı siz yazarsınız.')], '  '),
        "</dict>\n</plist>\n";
    exit;
}

if ($path !== '/setup') {
    missing();
}
header('Content-Type: text/html; charset=utf-8');
header("Content-Security-Policy: default-src 'none'; style-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'");
header('Referrer-Policy: no-referrer');
$who = $address !== '' ? $address : $t('your whole mail address', 'e-posta adresinizin tamamı');
?>
<!doctype html>
<html lang="<?= $tr ? 'tr' : 'en' ?>">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex">
<title><?= $h($t('Mail on your phone and computer', 'Telefonda ve bilgisayarda e-posta')) ?></title>
<link rel="stylesheet" href="/setup.css">
</head>
<body>
<main>
<h1><?= $h($t('Mail on your phone and computer', 'Telefonda ve bilgisayarda e-posta')) ?></h1>
<form method="get" action="/setup">
<label for="email"><?= $h($t('Your mail address', 'E-posta adresiniz')) ?></label>
<div class="row"><input id="email" name="email" type="email" required value="<?= $h($address) ?>"><button><?= $h($t('Show', 'Göster')) ?></button></div>
</form>
<?php if ($place === null): ?>
<p><?= $h($address !== '' ? $t('This server does not keep mail for that address.', 'Bu sunucuda o adresin postası yok.') : $t('Type your address to see your settings.', 'Ayarlarınızı görmek için adresinizi yazın.')) ?></p>
<?php else: ?>
<section>
<h2>iPhone, iPad, Mac</h2>
<?php if ($address !== ''): ?>
<p><a class="button" href="/apple.mobileconfig?email=<?= $h(rawurlencode($address)) ?>"><?= $h($t('Download the settings', 'Ayarları indir')) ?></a></p>
<p><?= $h($t('Open the file, then go to Settings and tap the downloaded profile. It asks for the password of the mailbox.', 'Dosyayı açın, sonra Ayarlar’a gidip indirilen profile dokunun. Posta kutusunun parolasını sorar.')) ?></p>
<?php else: ?>
<p><?= $h($t('Type your address above first.', 'Önce yukarıya adresinizi yazın.')) ?></p>
<?php endif ?>
</section>
<section>
<h2><?= $h($t('Thunderbird and Outlook', 'Thunderbird ve Outlook')) ?></h2>
<p><?= $h($t('Type your address and your password. The program finds the rest by itself.', 'Adresinizi ve parolanızı yazın. Gerisini program kendisi bulur.')) ?></p>
</section>
<section>
<h2><?= $h($t('Every other program', 'Diğer bütün programlar')) ?></h2>
<table>
<tr><th><?= $h($t('User name', 'Kullanıcı adı')) ?></th><td><?= $h($who) ?></td></tr>
<tr><th><?= $h($t('Password', 'Parola')) ?></th><td><?= $h($t('the one of the mailbox', 'posta kutusunun parolası')) ?></td></tr>
<tr><th><?= $h($t('Receiving (IMAP)', 'Gelen (IMAP)')) ?></th><td><code><?= $h($place['host']) ?></code>, <?= $h($t('port', 'bağlantı noktası')) ?> <code>993</code>, SSL/TLS</td></tr>
<tr><th><?= $h($t('Sending (SMTP)', 'Giden (SMTP)')) ?></th><td><code><?= $h($place['host']) ?></code>, <?= $h($t('port', 'bağlantı noktası')) ?> <code>465</code>, SSL/TLS</td></tr>
</table>
<details>
<summary><?= $h($t('Other ways', 'Başka yollar')) ?></summary>
<table>
<tr><th>POP3</th><td><code><?= $h($place['host']) ?></code>, <code>995</code>, SSL/TLS</td></tr>
<tr><th>SMTP</th><td><code><?= $h($place['host']) ?></code>, <code>587</code>, STARTTLS</td></tr>
</table>
</details>
</section>
<?php if ($dav !== ''): ?>
<section>
<h2><?= $h($t('Calendar and contacts', 'Takvim ve kişiler')) ?></h2>
<p><?= $h($t('They come with the settings above on iPhone, iPad and Mac. In Thunderbird add a calendar from the network and type your address. Android needs a small program for it, for example DAVx⁵.', 'iPhone, iPad ve Mac’te yukarıdaki ayarlarla birlikte gelir. Thunderbird’de ağdan bir takvim ekleyip adresinizi yazın. Android için küçük bir program gerekir, örneğin DAVx⁵.')) ?></p>
<table>
<tr><th><?= $h($t('Address', 'Adres')) ?></th><td><code><?= $h($place['dav']) ?></code></td></tr>
<tr><th><?= $h($t('Name and password', 'Ad ve parola')) ?></th><td><?= $h($t('the same as for mail', 'postayla aynı')) ?></td></tr>
</table>
</section>
<?php endif ?>
<?php endif ?>
</main>
</body>
</html>
