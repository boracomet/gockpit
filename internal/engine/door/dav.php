<?php
// Written by the panel. Changes in this file are lost.
// Calendars and contacts of a mailbox for phones and programs. The mail server says who may in; everything of one mailbox
// lies in a file of its own, and nothing here opens the file of another one.
declare(strict_types=1);

const HOME = '{{home}}/dav';
const LIBRARY = '{{dav}}/now/vendor/autoload.php';
const MOST = 100 << 20; // bytes for one mailbox

function leave(int $code, string $why): never
{
    http_response_code($code);
    header('Content-Type: text/plain; charset=utf-8');
    exit($why . "\n");
}

if (!is_file(LIBRARY) || !is_dir(HOME)) {
    leave(404, 'Not found');
}
if (($_SERVER['HTTPS'] ?? '') !== 'on') { // the password must not travel open
    leave(403, 'Only over https');
}
if (isset($_SERVER['PHP_AUTH_USER'])) {
    $_SERVER['PHP_AUTH_USER'] = strtolower(trim((string) $_SERVER['PHP_AUTH_USER']));
}
date_default_timezone_set('UTC');
set_error_handler(function (int $no, string $what, string $file, int $line) {
    if (error_reporting() & $no & ~(E_DEPRECATED | E_USER_DEPRECATED)) {
        throw new ErrorException($what, 0, $no, $file, $line);
    }
    return true;
});
require LIBRARY;

// Tries slows down whoever guesses passwords: after 20 wrong ones an address of the internet waits for ten minutes.
final class Tries
{
    private string $file;

    public function __construct()
    {
        $this->file = HOME . '/tries/' . substr(hash('sha256', (string) ($_SERVER['REMOTE_ADDR'] ?? '')), 0, 32);
    }

    public function tooMany(): bool
    {
        clearstatcache(true, $this->file);
        return @filemtime($this->file) > time() - 600 && @filesize($this->file) >= 20;
    }

    public function wrong(): void
    {
        if (@filemtime($this->file) <= time() - 600) {
            @unlink($this->file);
        }
        @file_put_contents($this->file, '.', FILE_APPEND);
    }
}

final class Password extends Sabre\DAV\Auth\Backend\AbstractBasic
{
    protected $principalPrefix = 'principals/';

    protected function validateUserPass($user, $password): bool
    {
        $user = (string) $user;
        $password = (string) $password;
        if (!fits($user) || $password === '' || strlen($password) > 1000 || strpbrk($password, "\r\n\0") !== false) {
            return false;
        }
        $tries = new Tries();
        if ($tries->tooMany()) {
            leave(429, 'Too many wrong passwords. Try again in ten minutes.');
        }
        $ok = $this->asked($user, $password);
        if ($ok === null) {
            leave(503, 'The mail server does not answer');
        }
        if (!$ok) {
            $tries->wrong();
        }
        return $ok;
    }

    // asked lets the mail server on this machine decide. null: it did not answer.
    private function asked(string $user, string $password): ?bool
    {
        $c = @stream_socket_client('tcp://127.0.0.1:143', $no, $why, 10);
        if ($c === false) {
            return null;
        }
        stream_set_timeout($c, 15);
        fgets($c, 4096);
        fwrite($c, 'a LOGIN {' . strlen($user) . "+}\r\n" . $user . ' {' . strlen($password) . "+}\r\n" . $password . "\r\n");
        $said = null;
        while (($l = fgets($c, 4096)) !== false) {
            if (str_starts_with($l, 'a ')) {
                $said = str_starts_with($l, 'a OK') ? true : (str_contains($l, '[UNAVAILABLE]') ? null : false);
                break;
            }
        }
        @fwrite($c, "b LOGOUT\r\n");
        fclose($c);
        return $said;
    }
}

function fits(string $address): bool
{
    return strlen($address) <= 254 && preg_match('~^[a-z0-9][a-z0-9._-]*@[a-z0-9][a-z0-9-]*(\.[a-z0-9-]+)+$~', $address) === 1 && !str_contains($address, '..');
}

// Just the person who is signed in. Others are not even named.
final class Person extends Sabre\DAVACL\PrincipalBackend\AbstractBackend
{
    public function __construct(private string $who)
    {
    }

    private function me(): array
    {
        return ['uri' => 'principals/' . $this->who, '{DAV:}displayname' => $this->who, '{http://sabredav.org/ns}email-address' => $this->who];
    }

    public function getPrincipalsByPrefix($prefix)
    {
        return $prefix === 'principals' ? [$this->me()] : [];
    }

    public function getPrincipalByPath($path)
    {
        return $path === 'principals/' . $this->who ? ['id' => 1] + $this->me() : null;
    }

    public function updatePrincipal($path, Sabre\DAV\PropPatch $patch)
    {
    }

    public function searchPrincipals($prefix, array $search, $test = 'allof')
    {
        return [];
    }

    public function getGroupMemberSet($principal)
    {
        return [];
    }

    public function getGroupMembership($principal)
    {
        return [];
    }

    public function setGroupMemberSet($principal, array $members)
    {
        throw new Sabre\DAV\Exception\Forbidden();
    }
}

// store opens the file of a mailbox, a new one with a calendar and an address book in it.
function store(string $address): PDO
{
    [$name, $domain] = explode('@', $address);
    $dir = HOME . '/' . $domain;
    if (!is_dir($dir) && !@mkdir($dir, 0700) && !is_dir($dir)) {
        throw new RuntimeException('no folder');
    }
    $db = new PDO('sqlite:' . $dir . '/' . $name . '.db', null, null, [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION, PDO::ATTR_TIMEOUT => 20]);
    $db->exec('PRAGMA max_page_count = ' . intdiv(MOST, 4096));
    $db->exec('PRAGMA secure_delete = ON');
    if ((int) $db->query('PRAGMA user_version')->fetchColumn() > 0) {
        return $db;
    }
    $db->exec('BEGIN IMMEDIATE');
    if ((int) $db->query('PRAGMA user_version')->fetchColumn() === 0) { // nobody was faster
        $db->exec(<<<'SQL'
            CREATE TABLE addressbooks (id integer primary key asc NOT NULL, principaluri text NOT NULL, displayname text, uri text NOT NULL, description text, synctoken integer DEFAULT 1 NOT NULL);
            CREATE TABLE cards (id integer primary key asc NOT NULL, addressbookid integer NOT NULL, carddata blob, uri text NOT NULL, lastmodified integer, etag text, size integer);
            CREATE UNIQUE INDEX cards_uri ON cards (addressbookid, uri);
            CREATE TABLE addressbookchanges (id integer primary key asc NOT NULL, uri text, synctoken integer NOT NULL, addressbookid integer NOT NULL, operation integer NOT NULL);
            CREATE INDEX addressbookid_synctoken ON addressbookchanges (addressbookid, synctoken);
            CREATE TABLE calendarobjects (id integer primary key asc NOT NULL, calendardata blob NOT NULL, uri text NOT NULL, calendarid integer NOT NULL, lastmodified integer NOT NULL, etag text NOT NULL, size integer NOT NULL, componenttype text, firstoccurence integer, lastoccurence integer, uid text);
            CREATE UNIQUE INDEX calendarobjects_uri ON calendarobjects (calendarid, uri);
            CREATE TABLE calendars (id integer primary key asc NOT NULL, synctoken integer DEFAULT 1 NOT NULL, components text NOT NULL);
            CREATE TABLE calendarinstances (id integer primary key asc NOT NULL, calendarid integer, principaluri text, access integer DEFAULT 1 NOT NULL, displayname text, uri text NOT NULL, description text, calendarorder integer, calendarcolor text, timezone text, transparent bool, share_href text, share_displayname text, share_invitestatus integer DEFAULT 2 NOT NULL, UNIQUE (principaluri, uri), UNIQUE (calendarid, principaluri), UNIQUE (calendarid, share_href));
            CREATE TABLE calendarchanges (id integer primary key asc NOT NULL, uri text, synctoken integer NOT NULL, calendarid integer NOT NULL, operation integer NOT NULL);
            CREATE INDEX calendarid_synctoken ON calendarchanges (calendarid, synctoken);
            CREATE TABLE calendarsubscriptions (id integer primary key asc NOT NULL, uri text NOT NULL, principaluri text NOT NULL, source text NOT NULL, displayname text, refreshrate text, calendarorder integer, calendarcolor text, striptodos bool, stripalarms bool, stripattachments bool, lastmodified int);
            CREATE TABLE schedulingobjects (id integer primary key asc NOT NULL, principaluri text NOT NULL, calendardata blob, uri text NOT NULL, lastmodified integer, etag text NOT NULL, size integer NOT NULL);
            CREATE TABLE propertystorage (id integer primary key asc NOT NULL, path text NOT NULL, name text NOT NULL, valuetype integer NOT NULL, value string);
            CREATE UNIQUE INDEX path_property ON propertystorage (path, name);
            SQL);
        $facts = json_decode((string) @file_get_contents('{{etc}}/mail.json'), true) ?: [];
        $tr = ($facts['domains'][$domain]['lang'] ?? '') === 'tr';
        $me = 'principals/' . $address;
        $db->exec("INSERT INTO calendars (id, components) VALUES (1, 'VEVENT,VTODO')");
        $db->prepare("INSERT INTO calendarinstances (calendarid, principaluri, uri, displayname, calendarcolor) VALUES (1, ?, 'calendar', ?, '#5b7fc7')")->execute([$me, $tr ? 'Takvim' : 'Calendar']);
        $db->prepare("INSERT INTO addressbooks (principaluri, uri, displayname) VALUES (?, 'contacts', ?)")->execute([$me, $tr ? 'Kişiler' : 'Contacts']);
        $db->exec('PRAGMA user_version = 1');
    }
    $db->exec('COMMIT');
    return $db;
}

// Sign in first. Only what comes after it is put together with the file of this mailbox.
$request = Sabre\HTTP\Sapi::getRequest();
$request->setBaseUrl('/dav/');
$response = new Sabre\HTTP\Response();
[$ok, $who] = (new Password())->check($request, $response);
if (!$ok) {
    header('WWW-Authenticate: Basic realm="Calendar and contacts", charset="UTF-8"');
    leave(401, 'Address and password of the mailbox');
}
$who = substr($who, strlen('principals/'));

// The password was looked at just now, so this one only says who it is.
$known = new class('principals/' . $who) implements Sabre\DAV\Auth\Backend\BackendInterface {
    public function __construct(private string $who)
    {
    }

    public function check(Sabre\HTTP\RequestInterface $request, Sabre\HTTP\ResponseInterface $response)
    {
        return [true, $this->who];
    }

    public function challenge(Sabre\HTTP\RequestInterface $request, Sabre\HTTP\ResponseInterface $response)
    {
    }
};
$facts = json_decode((string) @file_get_contents('{{etc}}/mail.json'), true) ?: [];
if (!empty($facts['domains'][substr($who, strpos($who, '@') + 1)]['away'])) {
    header('Retry-After: 60');
    leave(503, 'The calendars and contacts of this mailbox are on another server');
}
$person = new Person($who);
try {
    $db = store($who);
} catch (PDOException $e) {
    error_log('calendar of ' . $who . ': ' . $e->getMessage());
    leave(503, 'Try again later');
}
$server = new Sabre\DAV\Server([
    new Sabre\DAVACL\PrincipalCollection($person),
    new Sabre\CalDAV\CalendarRoot($person, new Sabre\CalDAV\Backend\PDO($db)),
    new Sabre\CardDAV\AddressBookRoot($person, new Sabre\CardDAV\Backend\PDO($db)),
]);
$server->setBaseUri('/dav/');
$server->debugExceptions = false;
Sabre\DAV\Server::$exposeVersion = false;
$server->addPlugin(new Sabre\DAV\Auth\Plugin($known));
$acl = new Sabre\DAVACL\Plugin();
$acl->allowUnauthenticatedAccess = false;
$acl->hideNodesFromListings = true;
$server->addPlugin($acl);
$server->addPlugin(new Sabre\CalDAV\Plugin());
$server->addPlugin(new Sabre\CardDAV\Plugin());
$server->addPlugin(new Sabre\DAV\Sync\Plugin());
$server->addPlugin(new Sabre\DAV\PropertyStorage\Plugin(new Sabre\DAV\PropertyStorage\Backend\PDO($db)));
$server->on('exception', function (Throwable $e) {
    if ($e instanceof PDOException && str_contains($e->getMessage(), 'full')) {
        leave(507, 'The calendars and contacts of this mailbox are full');
    }
    if (!$e instanceof Sabre\DAV\Exception) {
        error_log('calendar: ' . $e->getMessage() . ' in ' . basename($e->getFile()) . ':' . $e->getLine());
    }
});
$server->start();
