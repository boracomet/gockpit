package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/engine"
	"github.com/boracomet/gockpit/internal/panel"
)

// A command is one line of the help. The words before the first < or [ choose it.
type command struct {
	use  string
	help core.Text
	do   func(c *cmd) error
}

// cmd is what a command works with.
type cmd struct {
	context.Context
	flags
	*api.Client
}

var commands []command

func init() {
	commands = []command{
		{"status", core.T("the server and its services", "sunucu ve servisleri"), status},
		{"sites", core.T("all websites", "bütün web siteleri"), sites},
		{"sites add DOMAIN [--php 8.4|--node 24|--python 3.13|--static|--proxy URL] [--web apache] [--app wordpress] [--start CMD] [--ioncube] [--user EMAIL] | --image nginx:1.29 [--inside PORT] [--mount data:/data[:ro]]… [--env NAME=VALUE]… [--data on] [--registry-user NAME --registry-password P|-] | --compose FILE|- [--main NAME] [--var NAME=VALUE]…", core.T("make a website; --image makes a container, --compose several", "web sitesi oluştur; --image bir kapsayıcı, --compose birden çoğunu oluşturur"), siteAdd},
		{"sites show DOMAIN", core.T("everything about one site", "bir sitenin bütün bilgileri"), siteShow},
		{"sites set DOMAIN [--php 8.3] [--node 24] [--python 3.13] [--web nginx|apache|openlitespeed] [--ioncube on] [--memory MB] [--upload MB] [--cache on] [--pictures on] [--http3 off] [--waf on] [--https on] [--alias a.com,b.com] [--start CMD] [--git URL] [--main www|bare|off] [--hotlink on] [--friends a.com,b.com] [--robots off] [--page 404=/404.html] [--ini NAME=VALUE] [--without EXTENSION,…] [--targets \"http://10.0.0.2:3000 3,http://10.0.0.3:3000\"] [--stick on] [--env NAME=VALUE]… [--stopped on] [--image IMAGE] [--inside PORT] [--mount data:/data… or off] [--data on] [--registry-user NAME --registry-password P|-]", core.T("change a site", "siteyi değiştir"), siteSet},
		{"sites compose DOMAIN [FILE|-] [--main NAME] [--var NAME=VALUE]…", core.T("the containers of a site as a compose file, or set them from one", "sitenin kapsayıcılarını compose dosyası olarak göster ya da dosyadan ayarla"), siteCompose},
		{"sites build DOMAIN [--start restaurant] [--name NAME] [--again] [--from FILE|-] [--forms] [--publish] [--replace]", core.T("the site builder: begin, take in pages from a file (--json prints one), put them online", "site oluşturucu: başla, sayfaları dosyadan al (--json dosyayı verir), yayımla"), siteBuild},
		{"sites messages DOMAIN [--remove ID]", core.T("what visitors wrote into the forms of the site builder", "ziyaretçilerin site oluşturucunun formlarına yazdıkları"), siteMessages},
		{"sites update DOMAIN [--back]", core.T("move a container to the newest version of its image, or back to the one before", "kapsayıcıyı imajının en yeni sürümüne geçir ya da öncekine dön"), siteUpdate},
		{"sites redirect DOMAIN [FROM TO] [--temporary] [--name NAME] [--remove]", core.T("send visitors on; /old/* to /new/* takes everything below along", "ziyaretçileri yönlendir; /eski/* → /yeni/* altındaki her şeyi taşır"), siteRedirect},
		{"sites folder DOMAIN [FOLDER USER] [--password P] [--remove]", core.T("a password in front of one folder", "tek bir klasörün önüne parola"), siteFolder},
		{"sites gate DOMAIN [--only TR,DE | --except CN,RU | --open]", core.T("who gets in: countries and rules", "kimler girebilir: ülkeler ve kurallar"), siteGate},
		{"sites rule DOMAIN allow|block|ready|up|down|on|off|remove [NUMBER|NAME] [--path /admin] [--from ADDRESS,TR] [--method POST] [--agent NAME,…] [--note TEXT]", core.T("who may open what, read from the top: add a rule, take a ready one (ready lists them), or move, switch and delete one by its number", "kim neyi açabilir, yukarıdan aşağı okunur: kural ekle, hazır birini al (ready onları listeler) ya da numarasıyla taşı, aç, kapat, sil"), siteRule},
		{"sites try DOMAIN ADDRESS [PAGE] [--method POST] [--agent NAME]", core.T("would this visitor get in?", "bu ziyaretçi girebilir mi?"), siteTry},
		{"sites address DOMAIN [PATH TO | ready NAME | up|down|on|off|remove NUMBER | clear] [--match begins|ends|like] [--code 301|302|0|403|404|410|503] [--note TEXT] [--as htaccess|nginx|litespeed]", core.T("where addresses lead: list the rules, add one, take a ready one, or write them for another web server", "adresler nereye gider: kuralları listele, ekle, hazır birini al ya da başka web sunucusu için yaz"), siteAddress},
		{"sites header DOMAIN NAME [VALUE] [--files pictures|code|fonts|media|documents] [--remove]", core.T("a line browsers get along, such as Content-Security-Policy", "tarayıcıya gönderilen satır, örneğin Content-Security-Policy"), siteHeader},
		{"sites keep DOMAIN FILES TIME", core.T("how long browsers keep files: pictures 30d, text/html 0", "tarayıcılar dosyaları ne kadar saklasın: pictures 30d, text/html 0"), siteKeep},
		{"sites take DOMAIN [FILE] [--folder /blog] [--yes]", core.T("bring the rules of a .htaccess file or an nginx configuration; without --yes it only shows them", ".htaccess dosyasının ya da nginx ayarının kurallarını getir; --yes olmadan yalnızca gösterir"), siteTake},
		{"takeover [here|FOLDER|ARCHIVE|-] [--sites a.com,b.com] [--user EMAIL] [--no-files] [--server NAME] [--all] [--yes]", core.T("bring the sites of an nginx or Apache that runs without a panel; without --yes it only shows them", "panelsiz çalışan nginx ya da Apache'nin sitelerini getir; --yes olmadan yalnızca gösterir"), takeover},
		{"sites follow DOMAIN on|off", core.T("let the rules in the .htaccess file of a site work with nginx, too", "sitenin .htaccess dosyasındaki kurallar nginx ile de çalışsın"), siteFollow},
		{"convert FILE [--to nginx|htaccess|litespeed] [--folder /blog]", core.T("translate a .htaccess file for nginx, or the other way round", ".htaccess dosyasını nginx için çevir ya da tersi"), convert},
		{"sites restart DOMAIN", core.T("start its program again", "programını yeniden başlat"), siteDo("restart")},
		{"sites purge DOMAIN", core.T("empty its page store", "sayfa önbelleğini boşalt"), siteDo("purge")},
		{"sites remove DOMAIN --yes [--files] [--databases]", core.T("delete a site", "siteyi sil"), siteRemove},
		{"ssl DOMAIN", core.T("get a certificate now", "şimdi sertifika al"), siteTask("certificate")},
		{"deploy DOMAIN", core.T("bring the newest version from git", "git'ten en yeni sürümü getir"), siteTask("deploy")},
		{"logs DOMAIN [--which access|error|app|cron]", core.T("the last lines of a log", "günlüğün son satırları"), logs},
		{"run DOMAIN COMMAND…", core.T("run a command inside a site", "sitenin içinde komut çalıştır"), runIn},
		{"terminal [DOMAIN] [--account EMAIL] [--server NAME]", core.T("open a terminal: in a website, in everything of one account, or as root of another server", "terminal aç: bir sitenin içinde, bir hesabın tamamında ya da başka bir sunucuda root olarak"), openTerminal},
		{"databases", core.T("all databases", "bütün veritabanları"), databases},
		{"databases add NAME [--engine mysql|postgresql|mongodb] [--site DOMAIN] [--user EMAIL] [--password P]", core.T("make a database", "veritabanı oluştur"), databaseAdd},
		{"databases password NAME [--login USER]", core.T("give it a new password, or one of its other users", "ona ya da ek kullanıcılarından birine yeni parola ver"), databasePassword},
		{"databases users NAME", core.T("who reaches it", "kimler ulaşabiliyor"), databaseUsers},
		{"databases users add NAME USER [--read] [--password P]", core.T("one more user for it, with --read one that cannot change anything", "bir kullanıcı daha ekle; --read ile hiçbir şeyi değiştiremez"), databaseUserAdd},
		{"databases users set NAME USER --read on|off", core.T("let it only read, or change things too", "yalnızca okusun ya da değiştirebilsin"), databaseUserSet},
		{"databases users remove NAME USER", core.T("take a user away, the data stays", "kullanıcıyı sil, veriler kalır"), databaseUserRemove},
		{"databases remove NAME --yes", core.T("delete a database", "veritabanını sil"), databaseRemove},
		{"databases open NAME", core.T("an address that opens it in phpMyAdmin or Adminer, once", "phpMyAdmin ya da Adminer ile bir kez açan bir adres"), databaseOpen},
		{"databases tool [KIND TOOL]", core.T("which tool opens which kind: mariadb or mysql with phpmyadmin or adminer", "hangi türü hangi araç açar: mariadb ya da mysql için phpmyadmin ya da adminer"), databaseTool},
		{"cache [--user EMAIL]", core.T("fast memory of somebody's sites, and where it is", "sitelerin hızlı belleği ve yeri"), cache},
		{"cache on NAME [--memory MB] [--user EMAIL]", core.T("give the sites an own redis or memcached", "sitelere kendi redis ya da memcached belleğini ver"), cacheOn},
		{"cache off NAME [--user EMAIL]", core.T("take it away", "kapat"), cacheOff},
		{"databases export NAME FILE", core.T("write it into a file, - for the output", "bir dosyaya yaz, çıktı için -"), databaseExport},
		{"databases import NAME FILE", core.T("play a file into it, - for the input", "bir dosyayı içine aktar, girdi için -"), databaseImport},
		{"databases query NAME SQL", core.T("run SQL, for MongoDB a line such as db.people.find({})", "SQL çalıştır, MongoDB için db.kisiler.find({}) gibi bir satır"), databaseQuery},
		{"mail", core.T("domains with mail and their mailboxes", "e-postalı alan adları ve kutuları"), mailList},
		{"mail add DOMAIN", core.T("turn mail on for a domain", "alan adında e-postayı aç"), mailAdd},
		{"mail box ADDRESS [--password P] [--quota MB]", core.T("make or change a mailbox", "posta kutusu oluştur ya da değiştir"), mailBox},
		{"mail open ADDRESS", core.T("a link that opens this mailbox in the browser, once and within a minute", "bu posta kutusunu tarayıcıda açan bağlantı; bir kez ve bir dakika içinde çalışır"), mailOpen},
		{"mail away ADDRESS [--text TEXT] [--subject S] [--from 2026-12-31] [--until 2027-01-05] [--off]", core.T("the automatic answer while somebody is away", "biri yokken gidecek otomatik yanıt"), mailAway},
		{"mail spam ADDRESS|DOMAIN [--strength gentle|normal|strict|off] [--allow a.com,b@c.com] [--block a.com] [--forget a.com]", core.T("what goes into the spam folder", "spam klasörüne ne gider"), mailSpam},
		{"mail filter ADDRESS [--in from|to|subject --has TEXT] [--folder NAME|--forward ADDRESS|--trash] [--remove NUMBER]", core.T("sort mail by itself; without more it lists the filters", "postaları kendiliğinden ayır; tek başına süzgeçleri listeler"), mailFilter},
		{"mail server [--lists on|off] [--grey on|off] [--per-box N] [--per-domain N] [--per-site N] [--per-list N] [--server NAME]", core.T("the mail settings of a server: block lists of the internet, making strangers try again, receivers within an hour", "sunucunun e-posta ayarları: internetteki engel listeleri, yabancıları yeniden denetme, bir saatte alıcı sayısı"), mailServer},
		{"mail trace ADDRESS [--day 2026-12-31] [--server NAME]", core.T("what happened to the letters from or to an address", "bir adresten giden ya da o adrese gelen postalara ne oldu"), mailTrace},
		{"mail sending [--server NAME]", core.T("who sends how much, and who was stopped", "kim ne kadar gönderiyor, kim durduruldu"), mailSending},
		{"mail release ADDRESS|WEBSITE [--server NAME]", core.T("let a stopped sender go on", "durdurulan göndericiyi yeniden aç"), mailRelease},
		{"mail limit ADDRESS|DOMAIN N [--site] [--server NAME]", core.T("receivers within an hour for one mailbox, one mail domain or with --site one website; 0 the usual number, -1 no limit", "tek bir kutu, alan adı ya da --site ile web sitesi için saatte alıcı sayısı; 0 olağan sayı, -1 sınırsız"), mailLimit},
		{"mail forward FROM TO", core.T("send mail on to another address", "postayı başka adrese yönlendir"), mailForward},
		{"mail remove ADDRESS --yes", core.T("delete a mailbox with its mail, or a forward", "posta kutusunu postalarıyla ya da bir yönlendirmeyi sil"), mailRemove},
		{"mail queue [send|empty] [--server NAME]", core.T("mail that could not be delivered yet; send tries again, empty deletes it", "henüz teslim edilemeyen postalar; send yeniden dener, empty siler"), mailQueue},
		{"mail where DOMAIN here|elsewhere|spare [--main NAME]", core.T("where the mailboxes of a domain are: here, at another provider, or here only while the main server is away", "alan adının kutuları nerede: burada, başka bir sağlayıcıda ya da yalnızca asıl sunucu kapalıyken burada"), mailWhere},
		{"mail copy DOMAIN ADDRESS|off", core.T("a copy of all mail of a domain for one address", "alan adının bütün postalarının bir kopyası tek bir adrese"), mailCopy},
		{"mail out [DOMAIN] [--host NAME --user U --password P] [--port 587] [--straight] [--off] [--server NAME]", core.T("send through another server: all mail, or that of one domain; tried before it is saved", "başka bir sunucudan gönder: bütün postalar ya da tek bir alan adı; kaydetmeden önce denenir"), mailOut},
		{"mail import DOMAIN FILE", core.T("make many mailboxes from lines like name;password;MB, - reads what comes in", "ad;parola;MB gibi satırlardan çok kutu oluştur, - gelen metni okur"), mailImport},
		{"mail fetch ADDRESS --host NAME --password P [--user U] [--port 993|143] [--all] [--any-cert]", core.T("bring the mail of a mailbox over from another provider; may be done again", "bir kutunun postalarını başka bir sağlayıcıdan getir; yinelenebilir"), mailFetch},
		{"mail empty ADDRESS --yes [--older DAYS|--all]", core.T("delete the spam folder and the trash of a mailbox, letters older than some days, or all", "bir kutunun spam klasörünü ve çöpünü, belirli bir günden eski postaları ya da hepsini sil"), mailEmpty},
		{"mail lists DOMAIN", core.T("mailing lists: one letter to an address goes to many", "posta listeleri: bir adrese yazılan e-posta çok kişiye gider"), mailLists},
		{"mail list ADDRESS [--title TEXT] [--owners a@b.com] [--news|--talk] [--writers c@d.com] [--join on|off] [--tag on|off]", core.T("make or change a mailing list; --news lets only owners and writers send, --talk everybody on it", "posta listesi oluştur ya da değiştir; --news ile yalnızca sahipler ve yazarlar, --talk ile listedeki herkes yazar"), mailListSave},
		{"mail people ADDRESS [--add a@b.com,c@d.com] [--file LIST] [--remove a@b.com]", core.T("who is on a mailing list; add or remove people", "posta listesinde kimler var; kişi ekle ya da çıkar"), mailListPeople},
		{"mail unlist ADDRESS --yes", core.T("delete a mailing list", "posta listesini sil"), mailListRemove},
		{"mail records DOMAIN", core.T("the DNS records mail needs", "e-postanın gerektirdiği DNS kayıtları"), mailRecords},
		{"mail setup ADDRESS", core.T("what phones and mail programs need to know", "telefon ve posta programlarının bilmesi gerekenler"), mailSetup},
		{"mail cert DOMAIN", core.T("get the certificate for the mail of a domain now", "alan adının e-posta sertifikasını şimdi al"), mailCert},
		{"cron", core.T("scheduled jobs", "zamanlanmış işler"), cron},
		{"cron add DOMAIN WHEN COMMAND", core.T(`for instance "0 3 * * *" "php artisan backup"`, `örneğin "0 3 * * *" "php artisan backup"`), cronAdd},
		{"accounts", core.T("resellers and customers", "bayiler ve müşteriler"), accounts},
		{"accounts add EMAIL [--role customer|reseller|admin] [--plan NAME] [--name NAME] [--account SHORT] [--parent EMAIL] [--server NAME] [--invite]", core.T("make an account", "hesap oluştur"), accountAdd},
		{"accounts invite EMAIL", core.T("send a link to choose the password", "parola belirleme bağlantısı gönder"), accountInvite},
		{"accounts link EMAIL", core.T("a link that signs this person in once, within two minutes", "bu kişiyi iki dakika içinde bir kez içeri alan bağlantı"), accountLink},
		{"accounts pause EMAIL", core.T("switch an account and its sites off", "hesabı ve sitelerini duraklat"), accountPause(true)},
		{"accounts more EMAIL [--disk 5G] [--traffic 50G] [--domains 2] [--shell on] …", core.T("give one account more than its package; it stays when the package changes, 0 takes it back", "bir hesaba paketinden fazlasını ver; paket değişse de kalır, 0 geri alır"), accountMore},
		{"accounts resume EMAIL", core.T("switch it on again", "yeniden aç"), accountPause(false)},
		{"team", core.T("who else works in an account, with --as EMAIL for the one of somebody else", "hesapta başka kimler çalışıyor, başkasının hesabı için --as EPOSTA"), team},
		{"team add EMAIL [--may ROLE] [--parts a,b] [--sites a.com,b.com] [--look] [--name NAME] [--password P] [--invite]", core.T("let somebody work in the account", "birinin hesapta çalışmasına izin ver"), teamSave(true)},
		{"team set EMAIL [--may ROLE] [--parts a,b] [--sites a.com,b.com|all] [--look on|off] [--name NAME] [--password P] [--email NEW]", core.T("change what they may do", "yapabileceklerini değiştir"), teamSave(false)},
		{"team pause EMAIL", core.T("keep them out for now", "şimdilik içeri alma"), teamDo("pause", map[string]bool{"on": true})},
		{"team resume EMAIL", core.T("let them in again", "yeniden izin ver"), teamDo("pause", map[string]bool{"on": false})},
		{"team invite EMAIL", core.T("send a link to choose the password", "parola belirleme bağlantısı gönder"), teamDo("invite", nil)},
		{"team remove EMAIL --yes", core.T("take them off the team", "ekipten çıkar"), teamDo("remove", nil)},
		{"accounts terminal EMAIL on|off", core.T("the terminal and SSH for this one person, whatever the package says", "bu kişi için terminal ve SSH, paketi ne derse desin"), accountTerminal},
		{"traffic [EMAIL]", core.T("what visitors downloaded, by month and website", "ziyaretçilerin aya ve siteye göre indirdiği"), traffic},
		{"traffic open EMAIL", core.T("open sites that wait for the next month", "gelecek ayı bekleyen siteleri aç"), trafficOpen},
		{"accounts remove EMAIL --yes [--backups]", core.T("delete an account; its backups stay unless --backups is there", "hesabı sil; --backups yoksa yedekleri kalır"), accountRemove},
		{"password EMAIL [--password P] [--drop-code]", core.T("new password for the panel; --drop-code takes the second step, passkeys and Google away", "panel için yeni parola; --drop-code ikinci adımı, geçiş anahtarlarını ve Google bağlantısını kaldırır"), password},
		{"addresses", core.T("names of the panel: its own and those of resellers", "panelin adresleri: kendi adı ve bayilerinki"), addresses},
		{"addresses add NAME [--for EMAIL]", core.T("give a reseller an address of the panel; only they and their customers sign in there", "bir bayiye panel adresi ver; oradan yalnızca kendisi ve müşterileri girer"), addressAdd},
		{"addresses show NAME", core.T("its state and the DNS record it needs", "durumu ve gereken DNS kaydı"), addressShow},
		{"addresses check NAME", core.T("look whether it leads here and get its certificate", "buraya gelip gelmediğine bak ve sertifikasını al"), addressDo("check")},
		{"addresses allow EMAIL on|off", core.T("let a reseller add addresses without asking", "bayinin kendisinin adres eklemesine izin ver"), addressAllow},
		{"addresses remove NAME --yes", core.T("take an address away", "adresi kaldır"), addressDo("remove")},
		{"brand [--for EMAIL] [--name NAME] [--colour 3a6ea5|off] [--logo FILE] [--no-logo]", core.T("name, colour and logo of the panel, or of a reseller for their customers", "panelin ya da bir bayinin müşterilerine görünen adı, rengi ve logosu"), brandCmd},
		{"google [NAME] [--client ID] [--secret S] [--by-mail on|off] [--off]", core.T("sign-in with Google, for the panel or for one address", "Google ile giriş, panel ya da tek bir adres için"), google},
		{"passkeys", core.T("passkeys of an account, with --as EMAIL", "bir hesabın geçiş anahtarları, --as EPOSTA ile"), passkeys},
		{"passkeys remove NUMBER --yes", core.T("take a passkey away", "geçiş anahtarını kaldır"), passkeyRemove},
		{"second-step [off|staff|all]", core.T("who needs a second step to sign in", "girişte ikinci adım kime zorunlu"), secondStep},
		{"second-step customers [on|off] [--for EMAIL]", core.T("customers of a reseller need one", "bir bayinin müşterilerine zorunlu"), secondCustomers},
		{"second-step codes", core.T("ten new recovery codes, with --as EMAIL", "on yeni kurtarma kodu, --as EPOSTA ile"), secondCodes},
		{"second-step drop EMAIL --yes", core.T("for somebody who lost phone and codes: the password alone opens the account again", "telefonunu ve kodlarını kaybeden için: hesabı yeniden yalnızca parola açar"), secondDrop},
		{"plans", core.T("packages and their limits", "paketler ve sınırları"), plans},
		{"plans add NAME [--role customer|reseller] [--domains 5] [--disk 10G] [--ram 1G] [--cpu 100] [--iops 1000] [--io 50] [--traffic 100G] [--soft on] [--apps on] [--shell on] [--addresses on] [--without mail,ftp] …", core.T("make a package; every column of the list is a setting, off means no limit", "paket oluştur; listedeki her sütun bir ayardır, off sınırsız demektir"), planSave(true)},
		{"plans set NAME [--iops 500] [--without mail,ftp] [--with ftp] …", core.T("change a package for everybody who has it", "paketi, onu kullanan herkes için değiştir"), planSave(false)},
		{"plans remove NAME --yes", core.T("delete a package nobody has", "kimsenin kullanmadığı paketi sil"), planRemove},
		{"root-terminal [on|off]", core.T("may administrators open a terminal as root of this server in the browser; only root can change it, here", "yöneticiler bu sunucuda tarayıcıdan root terminali açabilsin mi; yalnızca root, burada değiştirebilir"), rootTerminal},
		{"servers", core.T("all servers", "bütün sunucular"), servers},
		{"servers add NAME", core.T("the command that joins another server", "başka bir sunucuyu bağlayan komut"), serverAdd},
		{"web [nginx|apache|openlitespeed|litespeed] [--key LICENCE] [--server NAME]", core.T("which web server answers", "hangi web sunucusu yanıt verir"), webServer},
		{"web http3 [on|off] [--server NAME]", core.T("HTTP/3, the newest way for browsers to reach the sites", "HTTP/3: tarayıcıların sitelere ulaştığı en yeni yol"), webHTTP3},
		{"software [--server NAME]", core.T("what is installed", "kurulu programlar"), software},
		{"software install NAME [--server NAME]", core.T("for instance php-8.4, node-24, mysql, phpmyadmin, mail, dns", "örneğin php-8.4, node-24, mysql, phpmyadmin, mail, dns"), softwareInstall},
		{"software remove NAME --yes [--server NAME]", core.T("take one away: mysql, mongodb, phpmyadmin, adminer", "birini kaldır: mysql, mongodb, phpmyadmin, adminer"), softwareRemove},
		{"updates [look] [--server NAME]", core.T("programs with a newer version", "yeni sürümü olan programlar"), updates},
		{"updates install [--safety] [--server NAME]", core.T("install them; --safety only takes the ones that close holes", "güncellemeleri kur; --safety yalnızca açık kapatanları alır"), updatesInstall},
		{"updates auto [on|off] [--server NAME]", core.T("security updates every night by themselves", "güvenlik güncellemeleri her gece kendiliğinden"), updatesAuto},
		{"updates panel [--server NAME]", core.T("put the newest version of the panel on a server; the websites keep running", "panelin en yeni sürümünü sunucuya kur; web siteleri çalışmaya devam eder"), updatesPanel},
		{"updates nights [on|off] [--server NAME]", core.T("new versions of the panel install themselves at night", "panelin yeni sürümleri gece kendiliğinden kurulur"), updatesNights},
		{"firewall [on|off|confirm]", core.T("show or switch the firewall", "güvenlik duvarını göster ya da değiştir"), firewall},
		{"firewall ban IP", core.T("lock an address out", "bir adresi engelle"), firewallIP("ban")},
		{"firewall unban IP", core.T("let it in again", "yeniden izin ver"), firewallIP("unban")},
		{"post [--host NAME] [--port 587] [--user U] [--password P] [--from ADDRESS]", core.T("how the panel itself sends e-mail; saves and sends a test", "panelin kendisi nasıl e-posta gönderir; kaydeder ve dener"), post},
		{"database", core.T("where the panel keeps its own data", "panelin kendi verilerini tuttuğu yer"), ownDatabase},
		{"database move ADDRESS [--replace]", databaseHelp, databaseMove},
		{"ai", core.T("AI programs that may use the panel", "paneli kullanabilen yapay zekâ programları"), aiList},
		{"ai add [NAME] [--for claude|codex|gemini|cursor|vscode] [--change]", core.T("connect an AI program with an app password of its own; without --change it may only look", "bir yapay zekâ programını kendine ait uygulama parolasıyla bağla; --change olmadan yalnızca bakar"), aiAdd},
		{"ai remove NUMBER", core.T("take its app password away", "uygulama parolasını geri al"), aiRemove},
		{"mcp [--look]", core.T("speak MCP over this terminal, for AI programs that come by SSH", "SSH ile gelen yapay zekâ programları için bu terminal üzerinden MCP konuş"), mcpLines},
		{"tasks", core.T("what runs or ran in the background", "arka plandaki işler"), tasks},
		{"tasks stop NUMBER", core.T("stop work that can be stopped, such as copying files", "durdurulabilen bir işi durdur, örneğin dosya kopyalama"), taskStop},
		{"api METHOD PATH [JSON]", core.T("any address of the panel, answered in JSON", "panelin her adresi, JSON yanıtla"), raw},
		{"version", core.T("the version of this program", "bu programın sürümü"), func(*cmd) error { fmt.Println(brand.Name, brand.Version); return nil }},
	}
	at := slices.IndexFunc(commands, func(c command) bool { return c.use == "cron" })
	commands = slices.Insert(commands, at, slices.Concat(dnsCommands(), accessCommands, scanCommands(), cloudCommands())...)
	at = slices.IndexFunc(commands, func(c command) bool { return c.use == "databases" })
	commands = slices.Insert(commands, at, fileCommands()...)
	at = slices.IndexFunc(commands, func(c command) bool { return c.use == "databases" })
	commands = slices.Insert(commands, at, appCommands()...)
	at = slices.IndexFunc(commands, func(c command) bool { return c.use == "firewall unban IP" })
	commands = slices.Insert(commands, at+1, vpnCommands()...)
	at = slices.IndexFunc(commands, func(c command) bool { return c.use == "team" })
	commands = slices.Insert(commands, at, orderCommands()...)
	at = slices.IndexFunc(commands, func(c command) bool { return strings.HasPrefix(c.use, "tasks") })
	commands = slices.Insert(commands, at, append(slices.Clone(watchCommands), extensionCommands()...)...)
	at = slices.IndexFunc(commands, func(c command) bool { return strings.HasPrefix(c.use, "web [") })
	commands = slices.Insert(commands, at, loadCommands...)
}

func init() { commands = slices.Concat(commands, backupCommands, moveCommands, importCommands) }

func help() {
	fmt.Printf("%s %s\n\n", brand.Name, brand.Version)
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 3, ' ', 0)
	fmt.Fprintf(w, "  %s\t%s\n", brand.Bin, tr("open the terminal view", "terminal görünümünü aç"))
	fmt.Fprintf(w, "  %s setup\t%s\n", brand.Bin, tr("put the panel on this server", "paneli bu sunucuya kur"))
	for _, c := range commands {
		head, _, _ := strings.Cut(c.use, " [")
		head, _, _ = strings.Cut(head, " --yes")
		fmt.Fprintf(w, "  %s %s\t%s\n", brand.Bin, head, c.help.In(locale))
	}
	fmt.Fprintf(w, "  %s update\t%s\n", brand.Bin, tr("fetch the newest version and use it, or the file you name", "en yeni sürümü ya da verdiğiniz dosyayı kur"))
	fmt.Fprintf(w, "  %s uninstall\t%s\n", brand.Bin, tr("take the panel off, the sites stay", "paneli kaldır, siteler kalır"))
	_ = w.Flush()
	fmt.Println("\n  " + tr("COMMAND --help shows its options. --json prints JSON. --as EMAIL acts as that person.", "KOMUT --help seçenekleri gösterir. --json JSON yazar. --as EPOSTA o kişi olarak çalışır."))
}

func cli(ctx context.Context, what string, f flags) error {
	if what == "" && terminal() {
		return terminalView(ctx)
	}
	if what == "" || what == "help" || what == "--help" || what == "-h" {
		help()
		return nil
	}
	words := append([]string{what}, f.args...)
	best, n := -1, 0
	for i, c := range commands {
		w := fixed(c.use)
		if len(w) > n && len(w) <= len(words) && slices.Equal(w, words[:len(w)]) {
			best, n = i, len(w)
		}
	}
	if best < 0 {
		return errors.New(tr("There is no command ", "Böyle bir komut yok: ") + what + ". " + brand.Bin + " help")
	}
	c := commands[best]
	f.args = words[n:]
	need, before, value := 0, "", false // what stands behind an --option belongs to it
	for _, w := range strings.Fields(strings.Split(c.use, "[")[0])[n:] {
		option := strings.HasPrefix(w, "--")
		if !option && !value && !strings.HasPrefix(before, "--") { // the word after an option belongs to it
			need++
		}
		before = w
		value = option
	}
	if f.on("help") || len(f.args) < need {
		fmt.Printf("%s %s\n  %s\n", brand.Bin, c.use, c.help.In(locale))
		if f.on("help") {
			return nil
		}
		return say("Something is missing.", "Eksik bir şey var.")
	}
	if len(f.args) > need && need == 0 && !strings.Contains(c.use, "[") {
		return errors.New(tr("There is no command ", "Böyle bir komut yok: ") + strings.Join(words, " ") + ". " + brand.Bin + " help")
	}
	if strings.Contains(c.use, " --yes") && !strings.Contains(c.use, "--forever") && !f.on("yes") { // [--yes] looks first
		return say("This cannot be undone. Add --yes when you are sure.", "Bu geri alınamaz. Eminseniz --yes ekleyin.")
	}
	x := &cmd{ctx, f, api.New(locale)}
	if who := f.get("as"); who != "" {
		p, err := x.person(who)
		if err == nil {
			x.As = id(p.ID)
		} else if x.As = strings.ToLower(who); !strings.Contains(who, "@") || x.Get(x, "/activity", nil) != nil { // somebody of a team stands in no list of accounts
			return err
		}
	}
	err := c.do(x)
	if !f.on("wait") {
		return err
	}
	if err != nil { // the terminal view called: it takes the screen back afterwards
		fmt.Println("▲ " + inWords(err))
	}
	line(tr("Press Enter to go back.", "Dönmek için Enter'a basın."))
	return nil
}

// line asks for one line on the terminal.
func line(question string) string {
	fmt.Print("\n" + question + " ")
	s, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.TrimSpace(s)
}

func fixed(use string) (out []string) {
	for _, w := range strings.Fields(use) {
		if strings.ToLower(w) != w || strings.HasPrefix(w, "[") || strings.HasPrefix(w, "-") {
			break
		}
		out = append(out, w)
	}
	return out
}

func terminal() bool {
	a, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	b, err := os.Stdout.Stat()
	return err == nil && a.Mode()&os.ModeCharDevice != 0 && b.Mode()&os.ModeCharDevice != 0
}

// show prints v as JSON or lets table write the lines.
func (c *cmd) show(v any, head []string, rows [][]string) error {
	if c.on("json") {
		e := json.NewEncoder(os.Stdout)
		e.SetIndent("", "  ")
		return e.Encode(v)
	}
	if len(rows) == 0 {
		fmt.Println(tr("Nothing here yet.", "Henüz bir şey yok."))
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 3, ' ', 0)
	if head != nil {
		fmt.Fprintln(w, strings.ToUpper(strings.Join(head, "\t")))
	}
	for _, r := range rows {
		fmt.Fprintln(w, strings.Join(r, "\t"))
	}
	return w.Flush()
}

// done prints the answer to an action and follows its work to the end.
func (c *cmd) done(d api.Done, err error) error {
	if err != nil {
		return err
	}
	if d.Task != 0 {
		tell := meter()
		c.Step = func(t api.Task) { tell(t.Done, t.All, t.What) }
		err := c.Watch(c, d.Task, func(s string) {
			if !c.on("json") {
				fmt.Print(s)
			}
		})
		if tell(0, 0, ""); err != nil {
			return err
		}
	}
	if c.on("json") {
		return json.NewEncoder(os.Stdout).Encode(d)
	}
	if d.Task != 0 {
		fmt.Println("● " + tr("Done.", "Tamam."))
	} else if d.Message != "" {
		fmt.Println("● " + d.Message)
	}
	for _, s := range d.Show {
		fmt.Printf("  %s: %s\n", s.Name, s.Value+s.Link)
	}
	return nil
}

func id(n int64) string { return strconv.FormatInt(n, 10) }

func when(at int64) string {
	if at == 0 {
		return "-"
	}
	return time.Unix(at, 0).Format("2006-01-02 15:04")
}

func size(n int64) string {
	f := float64(n)
	for _, u := range []string{"B", "KB", "MB", "GB"} {
		if f < 1024 {
			return strconv.FormatFloat(f, 'f', map[bool]int{true: 0, false: 1}[f >= 100 || u == "B"], 64) + " " + u
		}
		f /= 1024
	}
	return strconv.FormatFloat(f, 'f', 1, 64) + " TB"
}

func none(en, trText string, name string) error {
	return errors.New(tr(en, trText) + " " + name)
}

func (c *cmd) site(name string) (panel.Site, error) {
	var all []panel.Site
	if err := c.Get(c, "/sites", &all); err != nil {
		return panel.Site{}, err
	}
	d, err := core.Domain("domain", name)
	if err != nil {
		return panel.Site{}, err
	}
	for _, s := range all {
		if s.Domain == d || slices.Contains(s.Aliases, d) {
			return s, nil
		}
	}
	return panel.Site{}, none("There is no website", "Böyle bir web sitesi yok:", name)
}

func (c *cmd) people() ([]panel.User, []panel.Plan, error) {
	var out struct {
		People []panel.User `json:"people"`
		Plans  []panel.Plan `json:"plans"`
	}
	err := c.Get(c, "/customers", &out)
	return out.People, out.Plans, err
}

func (c *cmd) person(email string) (panel.User, error) {
	all, _, err := c.people()
	if err != nil {
		return panel.User{}, err
	}
	for _, p := range all {
		if strings.EqualFold(p.Email, email) || p.Account == email {
			return p, nil
		}
	}
	return panel.User{}, none("There is no account", "Böyle bir hesap yok:", email)
}

// server returns the number of the server named by --server, the first one without it.
func (c *cmd) server() (int64, error) {
	if name := c.get("server"); name != "" {
		return c.serverNamed(name)
	}
	return 1, nil
}

func (c *cmd) serverNamed(name string) (int64, error) {
	var all []panel.Server
	if err := c.Get(c, "/servers", &all); err != nil {
		return 0, err
	}
	for _, s := range all {
		if s.Name == name || id(s.ID) == name {
			return s.ID, nil
		}
	}
	return 0, none("There is no server", "Böyle bir sunucu yok:", name)
}

type serverView struct {
	Server panel.Server `json:"server"`
	State  struct {
		Away     string                `json:"away"`
		Info     engine.Info           `json:"info"`
		Hour     []engine.Sample       `json:"hour"`
		Services []engine.ServiceState `json:"services"`
		Web      engine.Web            `json:"web"`
	} `json:"state"`
}

func status(c *cmd) error {
	n, err := c.server()
	if err != nil {
		return err
	}
	var v serverView
	if err := c.Get(c, "/servers/"+id(n), &v); err != nil {
		return err
	}
	if c.on("json") {
		return c.show(v, nil, nil)
	}
	if v.State.Away != "" {
		return errors.New(v.State.Away)
	}
	i := v.State.Info
	fmt.Printf("%s   %s, %s, %d %s\n", i.Hostname, i.OS, i.Arch, i.Cores, tr("cores", "çekirdek"))
	if l := len(v.State.Hour); l > 0 {
		s := v.State.Hour[l-1]
		fmt.Printf("%s %.0f %%   %s %s / %s   %s %s / %s\n", tr("processor", "işlemci"), s.CPU, tr("memory", "bellek"), size(s.Memory), size(s.MemTotal), tr("disk", "disk"), size(s.Disk), size(s.DiskAll))
	}
	fmt.Println()
	rows := [][]string{}
	for _, s := range v.State.Services {
		mark := "●"
		if !s.Active {
			mark = "▲"
		}
		rows = append(rows, []string{mark, s.Title, s.State})
	}
	return c.show(nil, nil, rows)
}

func kind(s panel.Site) string {
	switch s.Kind {
	case core.KindPHP:
		return "PHP " + s.PHP.Version
	case core.KindNode:
		return "Node.js " + s.App.Version
	case core.KindPython:
		return "Python " + s.App.Version
	case core.KindContainer:
		return s.Container.Title()
	case core.KindStatic:
		return tr("plain files", "düz dosyalar")
	case core.KindProxy:
		return s.Proxy
	}
	return tr("program", "program")
}

func sites(c *cmd) error {
	var all []panel.Site
	if err := c.Get(c, "/sites", &all); err != nil {
		return err
	}
	rows := [][]string{}
	for _, s := range all {
		state := "●"
		if s.Suspended {
			state = tr("paused", "duraklatıldı")
		} else if s.CertError != nil {
			state = "▲ " + tr("no certificate", "sertifika yok")
		}
		rows = append(rows, []string{s.Title(), kind(s), s.Web, s.Owner, state})
	}
	return c.show(all, []string{tr("site", "site"), tr("runs on", "tür"), "web", tr("owner", "sahip"), tr("state", "durum")}, rows)
}

func siteAdd(c *cmd) error {
	in := panel.NewSite{Domain: c.args[0], WWW: !c.on("no-www"), Kind: core.KindPHP, Version: c.get("php"), Web: c.get("web"), Start: c.get("start"), App: c.get("app"), Proxy: c.get("proxy"),
		GitURL: c.get("git"), Branch: c.get("branch"), Title: c.get("title"), Admin: c.get("admin"), Pass: c.get("password"), Email: c.get("email"), IonCube: c.on("ioncube")}
	switch {
	case c.on("node"):
		in.Kind, in.Version = core.KindNode, c.get("node")
	case c.on("python"):
		in.Kind, in.Version = core.KindPython, c.get("python")
	case c.on("static"):
		in.Kind = core.KindStatic
	case c.on("proxy"):
		in.Kind = core.KindProxy
	case c.on("other"):
		in.Kind = core.KindOther
	case c.on("image"):
		in.Kind = core.KindContainer
	}
	x, _, err := container(c)
	if err != nil {
		return err
	}
	in.Image, in.Inside, in.Mounts, in.Data, in.Login, in.Secret = x.Image, x.Inside, x.Mounts, x.Data, x.User, x.Password
	if in.Env, err = variables(c, nil); err != nil {
		return err
	}
	if c.on("compose") {
		if in.ComposeFile, err = composeFile(c, c.get("compose")); err != nil {
			return err
		}
	}
	if a, ok := panel.AppByName(in.App); ok && !c.on("php") && !c.on("node") && !c.on("python") {
		in.Kind = a.Kind
	}
	if who := c.get("user"); who != "" {
		p, err := c.person(who)
		if err != nil {
			return err
		}
		in.User = p.ID
	}
	return c.done(c.Post(c, "/sites", in))
}

func siteShow(c *cmd) error {
	s, err := c.site(c.args[0])
	if err != nil {
		return err
	}
	if c.on("json") {
		return c.show(s, nil, nil)
	}
	var v struct {
		State panel.State
	}
	_ = c.Get(c, "/sites/"+id(s.ID), &v)
	rows := [][]string{{tr("domain", "alan adı"), s.Title()}, {tr("also", "ayrıca"), strings.Join(s.Aliases, ", ")}, {tr("runs on", "tür"), kind(s)}, {tr("web server", "web sunucusu"), s.Web}, {tr("owner", "sahip"), s.Owner},
		{tr("folder", "klasör"), "/home/" + s.Account + "/" + path.Join("sites", s.Dir)}, {tr("state", "durum"), v.State.State}, {tr("memory", "bellek"), size(v.State.Memory)}}
	rows = append(rows, containerRows(s, v.State.Image)...)
	if v.State.Cert != nil {
		rows = append(rows, []string{tr("certificate", "sertifika"), v.State.Cert.Issuer + ", " + v.State.Cert.Until.Format("2006-01-02")})
	}
	if s.CertError != nil {
		rows = append(rows, []string{"▲", s.CertError.In(locale)})
	}
	if p := v.State.Small; p != nil {
		if p.Busy && p.Copies == 0 {
			rows = append(rows, []string{tr("smaller pictures", "küçük resimler"), tr("the first copies are being made", "ilk kopyalar hazırlanıyor")})
			return c.show(nil, nil, rows)
		}
		rows = append(rows, []string{tr("smaller pictures", "küçük resimler"), fmt.Sprintf(tr("%d of %d, %s → %s (%d %% less), the copies take %s", "%d / %d, %s → %s (%% %d daha az), kopyalar %s yer kaplıyor"), p.Copies, p.Count, size(p.Before), size(p.After), p.Percent(), size(p.Used))})
		if p.Left > 0 {
			rows = append(rows, []string{"", fmt.Sprintf(tr("%d are waiting", "%d tanesi bekliyor"), p.Left)})
		}
		if p.Ruled > 0 {
			rows = append(rows, []string{"", fmt.Sprintf(tr("%d stay as they are because of .htaccess files", "%d tanesi .htaccess dosyaları yüzünden olduğu gibi kalıyor"), p.Ruled)})
		}
		if why := p.Why.In(locale); why != "" {
			rows = append(rows, []string{"▲", why})
		}
	}
	return c.show(nil, nil, rows)
}

func siteSet(c *cmd) error {
	s, err := c.site(c.args[0])
	if err != nil {
		return err
	}
	php, app, in := map[string]any{}, map[string]any{}, map[string]any{}
	num := func(m map[string]any, flag, key string) error {
		if !c.on(flag) {
			return nil
		}
		n, err := strconv.Atoi(c.get(flag))
		if err != nil {
			return errors.New("--" + flag + ": " + tr("a number, please", "bir sayı yazın"))
		}
		m[key] = n
		return nil
	}
	yes := func(m map[string]any, flag, key string) {
		if c.on(flag) {
			m[key] = c.get(flag) != "off"
		}
	}
	if err := errors.Join(num(php, "memory", "memory"), num(php, "upload", "upload"), num(php, "time", "time"), num(php, "children", "children"), num(php, "vars", "vars"), num(in, "rate", "rate")); err != nil {
		return err
	}
	yes(php, "ioncube", "ioncube")
	yes(php, "exec", "exec")
	yes(php, "errors", "errors")
	yes(in, "cache", "cache")
	yes(in, "pictures", "pictures")
	if c.on("http3") {
		in["no_http3"] = c.get("http3") == "off"
	}
	yes(in, "waf", "waf")
	yes(in, "https", "force_https")
	yes(in, "hsts", "hsts")
	yes(in, "hotlink", "hotlink")
	if c.on("robots") {
		in["no_robots"] = c.get("robots") == "off"
	}
	if c.on("main") {
		in["main"] = strings.TrimPrefix(c.get("main"), "off")
	}
	yes(in, "stick", "stick")
	if c.on("targets") {
		in["targets"] = strings.Split(c.get("targets"), ",")
	}
	if c.on("friends") {
		in["friends"] = names(c.get("friends"))
	}
	if c.on("without") {
		php["without"] = names(c.get("without"))
	}
	for flag, old := range map[string]map[string]string{"page": s.Pages, "ini": s.PHP.Ini} {
		if !c.on(flag) {
			continue
		}
		k, v, ok := strings.Cut(c.get(flag), "=")
		if !ok {
			return say("Write NAME=value. An empty value takes the line away.", "AD=değer yazın. Boş değer satırı kaldırır.")
		}
		m := maps.Clone(old)
		if m == nil {
			m = map[string]string{}
		}
		m[strings.TrimSpace(k)] = v
		if flag == "page" {
			in["pages"] = m
		} else {
			php["ini"] = m
		}
	}
	for _, k := range []core.Kind{core.KindPHP, core.KindNode, core.KindPython} {
		if c.on(string(k)) {
			in["kind"] = k
			if k == core.KindPHP {
				php["version"] = c.get(string(k))
			} else {
				app["version"] = c.get(string(k))
			}
		}
	}
	for flag, key := range map[string]string{"web": "web", "public": "public", "proxy": "proxy", "domain": "domain"} {
		if c.on(flag) {
			in[key] = c.get(flag)
		}
	}
	if c.on("alias") {
		in["aliases"] = names(c.get("alias"))
	}
	if c.on("start") {
		app["start"] = c.get("start")
	}
	if c.on("git") {
		in["git"] = map[string]string{"url": c.get("git"), "branch": c.get("branch")}
	}
	if c.on("env") {
		if app["env"], err = variables(c, s.App.Env); err != nil {
			return err
		}
	}
	yes(app, "stopped", "stopped")
	if x, err := containerSet(c); err != nil {
		return err
	} else if x != nil {
		in["container"] = x
		if c.on("image") {
			in["kind"] = core.KindContainer
		}
	}
	if len(php) > 0 {
		in["php"] = php
	}
	if len(app) > 0 {
		in["app"] = app
	}
	if len(in) == 0 {
		return say("Say what to change, for instance --php 8.3", "Neyin değişeceğini yazın, örneğin --php 8.3")
	}
	return c.done(c.Post(c, "/sites/"+id(s.ID), in))
}

func siteRedirect(c *cmd) error {
	s, err := c.site(c.args[0])
	if err != nil {
		return err
	}
	if len(c.args) == 1 {
		rows := [][]string{}
		for _, r := range s.Redirects {
			rows = append(rows, []string{r.Name + r.From, r.To, strconv.Itoa(r.Code)})
		}
		return c.show(s.Redirects, []string{tr("from", "nereden"), tr("to", "nereye"), tr("kind", "tür")}, rows)
	}
	in := map[string]any{"from": c.args[1], "name": c.get("name"), "code": 301, "remove": c.on("remove")}
	if c.on("temporary") {
		in["code"] = 302
	}
	if !c.on("remove") {
		if len(c.args) < 3 {
			return say("Say where the visitors go.", "Ziyaretçilerin nereye gideceğini yazın.")
		}
		in["to"] = c.args[2]
	}
	return c.done(c.Post(c, "/sites/"+id(s.ID)+"/redirects", in))
}

func siteFolder(c *cmd) error {
	s, err := c.site(c.args[0])
	if err != nil {
		return err
	}
	if len(c.args) < 3 {
		rows := [][]string{}
		for _, f := range s.Folders {
			for _, l := range f.Logins {
				rows = append(rows, []string{f.Path, l.Name})
			}
		}
		return c.show(s.Folders, []string{tr("folder", "klasör"), tr("user", "kullanıcı")}, rows)
	}
	password := c.get("password")
	if password == "" && !c.on("remove") {
		password = core.Password()
		defer func() { fmt.Printf("  %s: %s\n", tr("Password", "Parola"), password) }()
	}
	return c.done(c.Post(c, "/sites/"+id(s.ID)+"/folders", map[string]any{"path": c.args[1], "name": c.args[2], "password": password, "remove": c.on("remove")}))
}

// names splits a list a person typed.
func names(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' })
}

type gateView struct {
	Extra struct {
		Ready []struct {
			Name        string
			Title, Note core.Text
		}
		Try *panel.Verdict
	}
}

func siteGate(c *cmd) error {
	s, err := c.site(c.args[0])
	if err != nil {
		return err
	}
	in := map[string]any{}
	switch {
	case c.on("open"):
		in["mode"] = ""
	case c.get("only") != "":
		in["mode"], in["lands"] = core.GateOnly, names(c.get("only"))
	case c.get("except") != "":
		in["mode"], in["lands"] = core.GateNot, names(c.get("except"))
	default:
		who := tr("everybody", "herkes")
		var lands []string
		for _, l := range s.Gate.Lands {
			lands = append(lands, core.LandName(l).In(locale))
		}
		switch s.Gate.Mode {
		case core.GateOnly:
			who = tr("only from: ", "yalnızca: ") + strings.Join(lands, ", ")
		case core.GateNot:
			who = tr("everybody but: ", "şunlar dışında herkes: ") + strings.Join(lands, ", ")
		}
		rows := [][]string{}
		for i, r := range s.Gate.Rules {
			do := map[string]string{"allow": tr("let in", "içeri al"), "block": tr("stop", "durdur")}[r.Do]
			if r.Off {
				do += " (" + tr("off", "kapalı") + ")"
			}
			rows = append(rows, []string{fmt.Sprint(i + 1), do, strings.Join(r.From, ","), r.Path, r.Method, strings.Join(r.Agents, ","), r.Note})
		}
		if !c.on("json") {
			fmt.Println(tr("Countries", "Ülkeler") + ": " + who)
		}
		return c.show(s.Gate, []string{"#", tr("does", "ne yapar"), tr("from", "nereden"), tr("page", "sayfa"), tr("request", "istek"), tr("browser", "tarayıcı"), tr("note", "not")}, rows)
	}
	return c.done(c.Post(c, "/sites/"+id(s.ID)+"/gate", in))
}

func siteRule(c *cmd) error {
	s, err := c.site(c.args[0])
	if err != nil {
		return err
	}
	b := "/sites/" + id(s.ID) + "/gate"
	what := ""
	if len(c.args) > 1 {
		what = c.args[1]
	}
	switch what {
	case "allow", "block":
		return c.done(c.Post(c, b+"/rules", map[string]any{"do": what, "path": c.get("path"), "from": names(c.get("from")), "method": c.get("method"), "agents": names(c.get("agent")), "note": c.get("note")}))
	case "up", "down", "on", "off", "remove":
		n := 0
		if len(c.args) > 2 {
			n, _ = strconv.Atoi(c.args[2])
		}
		if n < 1 {
			return say("Say the number of the rule. “sites gate DOMAIN” lists them.", "Kuralın numarasını yazın. “sites gate ALANADI” hepsini listeler.")
		}
		return c.done(c.Post(c, b+"/do/"+what, map[string]any{"at": n}))
	case "ready":
		if len(c.args) > 2 {
			return c.done(c.Post(c, b+"/ready", map[string]any{"name": c.args[2], "address": c.get("from")}))
		}
		var v gateView
		if err := c.Get(c, b, &v); err != nil {
			return err
		}
		rows := [][]string{}
		for _, r := range v.Extra.Ready {
			rows = append(rows, []string{r.Name, r.Title.In(locale)})
		}
		return c.show(v.Extra.Ready, []string{tr("name", "ad"), tr("what it does", "ne yapar")}, rows)
	}
	return say("Say allow or block, and for whom.", "allow (içeri al) ya da block (durdur) yazın.")
}

func siteTry(c *cmd) error {
	if len(c.args) < 2 {
		return say("Say the address of the visitor.", "Ziyaretçinin adresini yazın.")
	}
	s, err := c.site(c.args[0])
	if err != nil {
		return err
	}
	q := url.Values{"address": {c.args[1]}, "method": {c.get("method")}, "agent": {c.get("agent")}}
	if len(c.args) > 2 {
		q.Set("path", c.args[2])
	}
	var v gateView
	if err := c.Get(c, "/sites/"+id(s.ID)+"/gate?"+q.Encode(), &v); err != nil {
		return err
	}
	t := v.Extra.Try
	if t == nil {
		return core.ErrNotFound
	}
	in := map[bool]string{true: tr("gets in", "girer"), false: tr("is kept out", "giremez")}[t.In]
	why := map[string]string{"rule": tr("rule ", "kural ") + fmt.Sprint(t.By), "countries": tr("countries", "ülkeler"), "blocked": tr("blocked addresses", "engellenen adresler"), "nothing": tr("nothing keeps visitors out", "ziyaretçileri durduran bir şey yok")}[t.Why]
	land := t.Land
	if land != "" && land != core.AtHome {
		land = core.LandName(land).In(locale)
	}
	return c.show(t, []string{tr("visitor", "ziyaretçi"), tr("country", "ülke"), tr("result", "sonuç"), tr("why", "neden")}, [][]string{{c.args[1], land, in, why}})
}

func siteDo(what string) func(*cmd) error {
	return func(c *cmd) error {
		s, err := c.site(c.args[0])
		if err != nil {
			return err
		}
		return c.done(c.Post(c, "/sites/"+id(s.ID)+"/do/"+what, nil))
	}
}

func siteTask(what string) func(*cmd) error {
	return func(c *cmd) error {
		s, err := c.site(c.args[0])
		if err != nil {
			return err
		}
		return c.done(c.Post(c, "/sites/"+id(s.ID)+"/"+what, nil))
	}
}

func siteRemove(c *cmd) error {
	s, err := c.site(c.args[0])
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/sites/"+id(s.ID)+"/remove", map[string]any{"confirm": s.Domain, "files": c.on("files"), "databases": c.on("databases")}))
}

func logs(c *cmd) error {
	s, err := c.site(c.args[0])
	if err != nil {
		return err
	}
	var v struct {
		Extra struct {
			Lines []string `json:"lines"`
		}
	}
	which := c.get("which")
	if which == "" {
		which = "access"
	}
	if err := c.Get(c, "/sites/"+id(s.ID)+"/logs?which="+url.QueryEscape(which), &v); err != nil {
		return err
	}
	for _, l := range v.Extra.Lines {
		fmt.Println(l)
	}
	return nil
}

func runIn(c *cmd) error {
	s, err := c.site(c.args[0])
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/sites/"+id(s.ID)+"/run", map[string]string{"command": strings.Join(c.args[1:], " ")}))
}

func (c *cmd) database(name string) (panel.Database, error) {
	var v struct {
		Databases []panel.Database `json:"databases"`
	}
	if err := c.Get(c, "/databases", &v); err != nil {
		return panel.Database{}, err
	}
	for _, d := range v.Databases {
		if d.Name == name {
			return d, nil
		}
	}
	return panel.Database{}, none("There is no database", "Böyle bir veritabanı yok:", name)
}

func databases(c *cmd) error {
	var v struct {
		Databases []panel.Database `json:"databases"`
	}
	if err := c.Get(c, "/databases", &v); err != nil {
		return err
	}
	rows := [][]string{}
	for _, d := range v.Databases {
		rows = append(rows, []string{d.Name, d.Engine, d.Login, size(d.Size), d.Owner})
	}
	return c.show(v.Databases, []string{tr("name", "ad"), tr("kind", "tür"), tr("user", "kullanıcı"), tr("size", "boyut"), tr("owner", "sahip")}, rows)
}

func databaseAdd(c *cmd) error {
	in := panel.NewDatabase{Name: c.args[0], Engine: c.get("engine"), Password: c.get("password")}
	if in.Engine == "" {
		in.Engine = "mariadb"
	}
	if d := c.get("site"); d != "" {
		s, err := c.site(d)
		if err != nil {
			return err
		}
		in.Site, in.User = s.ID, s.User
	} else if who := c.get("user"); who != "" {
		p, err := c.person(who)
		if err != nil {
			return err
		}
		in.User = p.ID
	}
	return c.done(c.Post(c, "/databases", in))
}

func databasePassword(c *cmd) error {
	d, err := c.database(c.args[0])
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/databases/"+id(d.ID)+"/password", map[string]string{"name": c.get("login"), "password": c.get("password")}))
}

func databaseUsers(c *cmd) error {
	d, err := c.database(c.args[0])
	if err != nil {
		return err
	}
	all := append([]core.DBUser{{Name: d.Login}}, d.Users...)
	rows := [][]string{}
	for _, x := range all {
		may := tr("everything", "her şey")
		if x.Read {
			may = tr("only read", "yalnızca okur")
		}
		rows = append(rows, []string{x.Name, may})
	}
	return c.show(all, []string{tr("user", "kullanıcı"), tr("may", "yetki")}, rows)
}

func databaseUserDo(c *cmd, what string, in panel.NewDataUser) error {
	d, err := c.database(c.args[0])
	if err != nil {
		return err
	}
	in.Name = c.args[1]
	return c.done(c.Post(c, "/databases/"+id(d.ID)+"/users"+what, in))
}

func databaseUserAdd(c *cmd) error {
	in := panel.NewDataUser{Access: panel.AccessAll, Password: c.get("password")}
	if c.on("read") && c.get("read") != "off" {
		in.Access = panel.AccessRead
	}
	return databaseUserDo(c, "", in)
}

func databaseUserSet(c *cmd) error {
	in := panel.NewDataUser{Access: panel.AccessAll}
	switch c.get("read") {
	case "off":
	case "on", "":
		if !c.on("read") {
			return errors.New(tr("Say --read on or --read off.", "--read on ya da --read off yazın."))
		}
		in.Access = panel.AccessRead
	}
	return databaseUserDo(c, "/access", in)
}

func databaseUserRemove(c *cmd) error { return databaseUserDo(c, "/remove", panel.NewDataUser{}) }

func databaseRemove(c *cmd) error {
	d, err := c.database(c.args[0])
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/databases/"+id(d.ID)+"/remove", map[string]string{"confirm": d.Name}))
}

// dataFor is the number of the person named with --user, 0 for oneself.
func (c *cmd) dataFor() (int64, error) {
	if who := c.get("user"); who != "" {
		p, err := c.person(who)
		return p.ID, err
	}
	return 0, nil
}

func cache(c *cmd) error {
	who, err := c.dataFor()
	if err != nil {
		return err
	}
	var v struct {
		Caches []core.Cache `json:"caches"`
	}
	if err := c.Get(c, "/databases?user="+id(who), &v); err != nil {
		return err
	}
	rows := [][]string{}
	for _, x := range v.Caches {
		state := tr("off", "kapalı")
		switch {
		case x.Memory > 0 && x.Running:
			state = tr("on", "açık")
		case x.Memory > 0:
			state = tr("stopped", "durdu")
		case !x.Installed:
			state = tr("not installed", "kurulu değil")
		}
		most := ""
		if x.Memory > 0 {
			most = strconv.Itoa(x.Memory) + " MB"
		}
		rows = append(rows, []string{x.Name, state, most, x.URL})
	}
	return c.show(v.Caches, []string{tr("kind", "tür"), tr("state", "durum"), tr("memory", "bellek"), tr("where", "yeri")}, rows)
}

func cacheOn(c *cmd) error {
	mb := 64
	if v := c.get("memory"); v != "" {
		var err error
		if mb, err = strconv.Atoi(v); err != nil || mb < 1 {
			return core.Bad("memory", core.T("Write the memory as a number of MB.", "Belleği MB olarak bir sayıyla yazın."))
		}
	}
	return setCache(c, mb)
}

func cacheOff(c *cmd) error { return setCache(c, 0) }

func setCache(c *cmd, mb int) error {
	who, err := c.dataFor()
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/databases/cache", map[string]any{"name": c.args[0], "memory": mb, "user": who}))
}

func databaseOpen(c *cmd) error {
	d, err := c.database(c.args[0])
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/databases/"+id(d.ID)+"/open", nil))
}

func databaseTool(c *cmd) error {
	if len(c.args) == 2 {
		return c.done(c.Post(c, "/tools", map[string]string{c.args[0]: c.args[1]}))
	}
	if len(c.args) > 0 {
		return core.Bad("", core.T("Say the kind of database and the tool, for instance: mysql adminer.", "Veritabanı türünü ve aracı yazın, örneğin: mysql adminer."))
	}
	var v struct {
		Kinds []core.DBKind     `json:"kinds"`
		Tools map[string]string `json:"tools"`
	}
	if err := c.Get(c, "/software", &v); err != nil {
		return err
	}
	rows := [][]string{}
	for _, k := range v.Kinds {
		rows = append(rows, []string{k.Name, v.Tools[k.Name], strings.Join(k.Tools, ", ")})
	}
	return c.show(v.Tools, []string{tr("kind", "tür"), tr("opens in", "açan araç"), tr("choice", "seçenekler")}, rows)
}

func databaseExport(c *cmd) error {
	d, err := c.database(c.args[0])
	if err != nil {
		return err
	}
	if c.args[1] == "-" {
		return c.Do(c, http.MethodGet, "/databases/"+id(d.ID)+"/export", nil, os.Stdout)
	}
	f, err := os.OpenFile(c.args[1], os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := errors.Join(c.Do(c, http.MethodGet, "/databases/"+id(d.ID)+"/export", nil, f), f.Close()); err != nil {
		_ = os.Remove(c.args[1])
		return err
	}
	fmt.Println("● " + c.args[1])
	return nil
}

func databaseImport(c *cmd) error {
	d, err := c.database(c.args[0])
	if err != nil {
		return err
	}
	in := os.Stdin
	if c.args[1] != "-" {
		if in, err = os.Open(c.args[1]); err != nil {
			return err
		}
		defer in.Close()
	}
	var a api.Done
	err = c.Do(c, http.MethodPut, "/databases/"+id(d.ID)+"/import", in, &a)
	return c.done(a, err)
}

func databaseQuery(c *cmd) error {
	d, err := c.database(c.args[0])
	if err != nil {
		return err
	}
	a, err := c.Post(c, "/databases/"+id(d.ID)+"/query", map[string]string{"sql": strings.Join(c.args[1:], " ")})
	if err != nil {
		return err
	}
	var all []engine.Result
	if err := json.Unmarshal(a.Data, &all); err != nil {
		return err
	}
	if len(all) == 0 && !c.on("json") {
		fmt.Println("● " + tr("Done.", "Tamam."))
	}
	for _, r := range all {
		if len(r.Columns) == 0 {
			fmt.Println("●", r.Affected, tr("rows changed", "satır değişti"))
			continue
		}
		rows := [][]string{}
		for _, x := range r.Rows {
			row := []string{}
			for _, v := range x {
				if v == nil {
					row = append(row, "NULL")
				} else {
					row = append(row, strings.NewReplacer("\n", "⏎", "\t", " ").Replace(*v))
				}
			}
			rows = append(rows, row)
		}
		if err := c.show(r, r.Columns, rows); err != nil {
			return err
		}
	}
	return nil
}

func records(c *cmd, all []core.Record) error {
	rows := [][]string{}
	for _, r := range all {
		v := r.Value
		if r.Prio > 0 {
			v = strconv.Itoa(r.Prio) + " " + v
		}
		rows = append(rows, []string{r.Name, r.Type, v})
	}
	return c.show(all, []string{tr("name", "ad"), tr("kind", "tür"), tr("value", "değer")}, rows)
}

func (c *cmd) zones() ([]panel.Zone, error) {
	var v struct {
		Zones []panel.Zone `json:"zones"`
	}
	err := c.Get(c, "/dns", &v)
	return v.Zones, err
}

func (c *cmd) zone(name string) (panel.Zone, error) {
	all, err := c.zones()
	if err != nil {
		return panel.Zone{}, err
	}
	d, err := core.Domain("domain", name)
	if err != nil {
		return panel.Zone{}, err
	}
	for _, z := range all {
		if z.Name == d {
			return z, nil
		}
	}
	return panel.Zone{}, none("The DNS of this domain is not here:", "Bu alan adının DNS'i burada değil:", name)
}

func cron(c *cmd) error {
	var v struct {
		Jobs []panel.Job `json:"jobs"`
	}
	if err := c.Get(c, "/cron", &v); err != nil {
		return err
	}
	rows := [][]string{}
	for _, j := range v.Jobs {
		last := "-"
		if j.Last != nil {
			last = when(j.Last.At)
			if !j.Last.OK && !j.Last.Running {
				last = "▲ " + last
			}
		}
		rows = append(rows, []string{core.ShowDomain(j.Domain), j.When, j.Command, last})
	}
	return c.show(v.Jobs, []string{tr("site", "site"), tr("when", "zaman"), tr("command", "komut"), tr("last", "son")}, rows)
}

func cronAdd(c *cmd) error {
	s, err := c.site(c.args[0])
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/cron", core.Job{Site: s.ID, When: c.args[1], Command: strings.Join(c.args[2:], " ")}))
}

func accounts(c *cmd) error {
	all, plans, err := c.people()
	if err != nil {
		return err
	}
	name := map[int64]string{}
	for _, p := range plans {
		name[p.ID] = p.Name
	}
	rows := [][]string{}
	for _, p := range all {
		state := "●"
		if p.Suspended {
			state = tr("paused", "duraklatıldı")
		} else if p.Over {
			state = tr("traffic used up", "trafik bitti")
		}
		rows = append(rows, []string{p.Email, p.Name, p.Account, p.Role, name[p.Plan] + plus(p), state})
	}
	return c.show(all, []string{tr("e-mail", "e-posta"), tr("name", "ad"), tr("short name", "kısa ad"), tr("kind", "tür"), tr("package", "paket"), tr("state", "durum")}, rows)
}

func accountAdd(c *cmd) error {
	in := panel.NewPerson{Email: c.args[0], Role: c.get("role"), Name: c.get("name"), Account: c.get("account"), Password: c.get("password"), Locale: locale, Invite: c.on("invite")}
	if in.Role == "" {
		in.Role = panel.Customer
	}
	if in.Name == "" {
		in.Name, _, _ = strings.Cut(in.Email, "@")
	}
	var err error
	if in.Plan, in.Parent, err = c.planAndParent(in.Role); err != nil {
		return err
	}
	if in.Server, err = c.server(); err != nil {
		return err
	}
	return c.done(c.Post(c, "/customers", in))
}

// planAndParent are --plan, or the first package for this role, and --parent of a new account.
func (c *cmd) planAndParent(role string) (plan, parent int64, err error) {
	people, plans, err := c.people()
	if err != nil {
		return 0, 0, err
	}
	for _, p := range plans {
		if p.Role == role && (c.get("plan") == "" || strings.EqualFold(p.Name, c.get("plan"))) {
			plan = p.ID
			break
		}
	}
	if who := c.get("parent"); who != "" {
		i := slices.IndexFunc(people, func(p panel.User) bool { return strings.EqualFold(p.Email, who) })
		if i < 0 {
			return 0, 0, none("There is no account", "Böyle bir hesap yok:", who)
		}
		parent = people[i].ID
	}
	return plan, parent, nil
}

func updates(c *cmd) error {
	s, err := c.server()
	if err != nil {
		return err
	}
	at := "/servers/" + id(s) + "/updates"
	if len(c.args) > 0 && c.args[0] == "look" {
		if _, err := c.Post(c, at+"/look", nil); err != nil {
			return err
		}
	}
	var in struct {
		Updates engine.Updates `json:"updates"`
	}
	if err := c.Get(c, at, &in); err != nil {
		return err
	}
	if v := in.Updates.Self; !c.on("json") {
		fmt.Printf("%s %s", brand.Name, v.Now)
		if v.New != "" {
			fmt.Printf(tr(", %s is ready: %s updates panel", ", %s hazır: %s updates panel"), v.New, brand.Bin)
		}
		fmt.Println()
		if v.Last != nil && !v.Last.OK {
			fmt.Printf(tr("▲ %s could not be installed: %s\n", "▲ %s kurulamadı: %s\n"), v.Last.To, v.Last.Text.In(locale))
		}
	}
	rows := [][]string{}
	for _, u := range in.Updates.List {
		why := ""
		if u.Safety {
			why = tr("security", "güvenlik")
		}
		rows = append(rows, []string{u.Name, u.From, u.To, why})
	}
	if len(rows) == 0 && !c.on("json") {
		fmt.Println(tr("Everything is up to date.", "Her şey güncel."))
		return nil
	}
	return c.show(in.Updates, []string{tr("program", "program"), tr("now", "şimdi"), tr("new", "yeni"), ""}, rows)
}

func updatesInstall(c *cmd) error {
	s, err := c.server()
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/servers/"+id(s)+"/updates/install", map[string]bool{"safety": c.on("safety")}))
}

func updatesAuto(c *cmd) error {
	s, err := c.server()
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/servers/"+id(s)+"/updates/auto", map[string]bool{"on": len(c.args) == 0 || c.args[0] != "off"}))
}

func updatesPanel(c *cmd) error {
	s, err := c.server()
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/servers/"+id(s)+"/updates/self", nil))
}

func updatesNights(c *cmd) error {
	s, err := c.server()
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/servers/"+id(s)+"/updates/selfauto", map[string]bool{"on": len(c.args) == 0 || c.args[0] != "off"}))
}

func accountInvite(c *cmd) error {
	p, err := c.person(c.args[0])
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/customers/"+id(p.ID)+"/invite", nil))
}

func accountLink(c *cmd) error {
	p, err := c.person(c.args[0])
	if err != nil {
		return err
	}
	var out struct {
		Data struct {
			Link string `json:"link"`
		} `json:"data"`
	}
	if err := c.Do(c, http.MethodPost, "/customers/"+id(p.ID)+"/link", struct{}{}, &out); err != nil {
		return err
	}
	fmt.Println(out.Data.Link)
	return nil
}

// post shows how the panel itself sends mail, or changes it and sends a test.
func post(c *cmd) error {
	var in struct {
		Post    panel.Post      `json:"post"`
		Can     bool            `json:"can_post"`
		Letters []panel.Written `json:"letters"`
	}
	if err := c.Get(c, "/settings", &in); err != nil {
		return err
	}
	set := false
	for k, v := range map[string]*string{"host": &in.Post.Host, "user": &in.Post.User, "password": &in.Post.Password, "from": &in.Post.From} {
		if c.on(k) {
			*v, set = c.get(k), true
		}
	}
	if c.on("port") {
		n, err := strconv.Atoi(c.get("port"))
		if err != nil {
			return err
		}
		in.Post.Port, set = n, true
	}
	if set {
		return c.done(c.Post(c, "/settings/post", in.Post))
	}
	if !c.on("json") {
		where := in.Post.Host
		if where == "" {
			where = tr("the mail server of this machine", "bu makinenin e-posta sunucusu")
		}
		if !in.Can {
			where += tr(" (does not answer)", " (yanıt vermiyor)")
		}
		fmt.Println(tr("Letters go through", "İletiler şuradan gider:"), where)
	}
	rows := [][]string{}
	for _, l := range in.Letters {
		state := tr("waiting", "bekliyor")
		if l.Sent > 0 {
			state = "●"
		} else if l.Due == 0 {
			state = tr("given up", "vazgeçildi")
		}
		rows = append(rows, []string{l.To, l.Subject, state, l.Error})
	}
	return c.show(in, []string{tr("to", "kime"), tr("subject", "konu"), tr("state", "durum"), tr("why", "neden")}, rows)
}

func accountPause(on bool) func(*cmd) error {
	return func(c *cmd) error {
		p, err := c.person(c.args[0])
		if err != nil {
			return err
		}
		return c.done(c.Post(c, "/customers/"+id(p.ID)+"/pause", map[string]bool{"on": on}))
	}
}

func traffic(c *cmd) error {
	at := "/account/usage"
	if len(c.args) > 0 {
		p, err := c.person(c.args[0])
		if err != nil {
			return err
		}
		at = "/customers/" + id(p.ID)
	}
	var in struct {
		Traffic panel.TrafficUse `json:"traffic"`
	}
	if err := c.Get(c, at, &in); err != nil {
		return err
	}
	rows := [][]string{}
	for _, m := range in.Traffic.Months {
		rows = append(rows, []string{m.Month, size(m.Bytes), strconv.FormatInt(m.Hits, 10)})
	}
	for _, s := range in.Traffic.Sites {
		name := core.ShowDomain(s.Domain)
		if s.Site == 0 {
			name = tr("deleted websites", "silinmiş siteler")
		}
		rows = append(rows, []string{"  " + name, size(s.Bytes), strconv.FormatInt(s.Hits, 10)})
	}
	return c.show(in.Traffic, []string{tr("month", "ay"), tr("traffic", "trafik"), tr("requests", "istek")}, rows)
}

func trafficOpen(c *cmd) error {
	p, err := c.person(c.args[0])
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/customers/"+id(p.ID)+"/traffic", nil))
}

func accountRemove(c *cmd) error {
	p, err := c.person(c.args[0])
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/customers/"+id(p.ID)+"/remove", map[string]any{"confirm": p.Account, "backups": c.on("backups")}))
}

func password(c *cmd) error {
	p := c.get("password")
	if p == "" {
		p = core.Password()
	}
	if _, err := c.Post(c, "/local/password", map[string]any{"email": c.args[0], "password": p, "drop_code": c.on("drop-code")}); err != nil {
		return err
	}
	fmt.Println("● " + tr("New password for the panel:", "Panelin yeni parolası:"))
	fmt.Println("  " + p)
	return nil
}

func plans(c *cmd) error {
	_, all, err := c.people()
	if err != nil {
		return err
	}
	head := []string{tr("package", "paket"), tr("for", "tür")}
	for _, f := range panel.Fields {
		head = append(head, f.Title.In(locale))
	}
	head = append(head, tr("without", "olmayanlar"))
	rows := [][]string{}
	for _, p := range all {
		r := []string{p.Name, p.Role}
		for _, f := range panel.Fields {
			r = append(r, f.Show(f.Of(p.Limits), locale))
		}
		r = append(r, strings.Join(p.Limits.Off, ","))
		rows = append(rows, r)
	}
	return c.show(all, head, rows)
}

func (c *cmd) plan(name string) (panel.Plan, error) {
	_, all, err := c.people()
	if err != nil {
		return panel.Plan{}, err
	}
	for _, p := range all {
		if strings.EqualFold(p.Name, name) {
			return p, nil
		}
	}
	return panel.Plan{}, none("There is no package", "Böyle bir paket yok:", name)
}

func planSave(fresh bool) func(*cmd) error {
	return func(c *cmd) error {
		p, at := panel.Plan{Name: c.args[0], Role: panel.Customer}, "/plans"
		p.Limits.Apps = true
		if fresh {
			for _, f := range panel.Fields {
				f.Set(&p.Limits, f.Standard)
			}
		} else {
			var err error
			if p, err = c.plan(c.args[0]); err != nil {
				return err
			}
			at += "/" + id(p.ID)
		}
		if c.on("role") {
			p.Role = c.get("role")
		}
		for _, f := range panel.Fields {
			if !c.on(f.Key) {
				continue
			}
			n, err := f.Read(c.get(f.Key))
			if err != nil {
				return err
			}
			f.Set(&p.Limits, n)
		}
		for flag, to := range map[string]*bool{"apps": &p.Limits.Apps, "shell": &p.Limits.Shell, "soft": &p.Limits.Soft, "oversell": &p.Limits.Oversell, "addresses": &p.Limits.Addresses} {
			if c.on(flag) {
				*to = c.get(flag) != "off"
			}
		}
		p.Limits.Off = append(p.Limits.Off, names(c.get("without"))...)
		for _, k := range names(c.get("with")) {
			if !slices.ContainsFunc(panel.Features, func(f panel.Part) bool { return f.Key == k }) {
				return core.Bad("with", core.Tf("There is no part called %s.", "%s adında bir bölüm yok.", k))
			}
			p.Limits.Off = slices.DeleteFunc(p.Limits.Off, func(have string) bool { return have == k })
		}
		return c.done(c.Post(c, at, p))
	}
}

func planRemove(c *cmd) error {
	p, err := c.plan(c.args[0])
	if err != nil {
		return err
	}
	if !c.on("yes") {
		return say("Add --yes to delete the package.", "Paketi silmek için --yes ekleyin.")
	}
	return c.done(c.Post(c, "/plans/"+id(p.ID)+"/remove", nil))
}

func servers(c *cmd) error {
	var all []struct {
		panel.Server
		State struct {
			Away string      `json:"away"`
			Info engine.Info `json:"info"`
			Web  engine.Web  `json:"web"`
		}
	}
	if err := c.Get(c, "/servers", &all); err != nil {
		return err
	}
	rows := [][]string{}
	for _, s := range all {
		state := "●"
		if !s.Joined {
			state = tr("waiting for its command", "komutunu bekliyor")
		} else if s.State.Away != "" {
			state = "▲ " + tr("no answer", "yanıt yok")
		}
		rows = append(rows, []string{s.Name, s.Address, s.State.Info.OS, s.State.Web.Front, strconv.Itoa(s.Sites), state})
	}
	return c.show(all, []string{tr("name", "ad"), tr("address", "adres"), "os", "web", tr("sites", "site"), tr("state", "durum")}, rows)
}

func serverAdd(c *cmd) error {
	return c.done(c.Post(c, "/servers", map[string]string{"name": strings.Join(c.args, " ")}))
}

func webServer(c *cmd) error {
	n, err := c.server()
	if err != nil {
		return err
	}
	if len(c.args) > 0 {
		return c.done(c.Post(c, "/servers/"+id(n)+"/web", map[string]string{"front": c.args[0], "key": c.get("key")}))
	}
	var v serverView
	if err := c.Get(c, "/servers/"+id(n), &v); err != nil {
		return err
	}
	rows := [][]string{}
	for _, w := range v.State.Web.Choices {
		mark := " "
		if w.Name == v.State.Web.Front {
			mark = "●"
		}
		rows = append(rows, []string{mark, w.Name, w.Title, w.Note.In(locale)})
	}
	h := v.State.Web.HTTP3
	switch {
	case !h.Can:
		rows = append(rows, []string{" ", "http3", "HTTP/3", h.Why.In(locale)})
	case h.Shut:
		rows = append(rows, []string{"▲", "http3", "HTTP/3", tr("The firewall keeps UDP 443 closed.", "Güvenlik duvarı UDP 443'ü kapalı tutuyor.")})
	case h.On:
		rows = append(rows, []string{"●", "http3", "HTTP/3", tr("on", "açık")})
	default:
		rows = append(rows, []string{" ", "http3", "HTTP/3", tr("off", "kapalı")})
	}
	return c.show(v.State.Web, nil, rows)
}

func webHTTP3(c *cmd) error {
	if len(c.args) != 1 || c.args[0] != "on" && c.args[0] != "off" {
		return say("Write on or off.", "on ya da off yazın.")
	}
	n, err := c.server()
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/servers/"+id(n)+"/http3", map[string]bool{"on": c.args[0] == "on"}))
}

func software(c *cmd) error {
	n, err := c.server()
	if err != nil {
		return err
	}
	var v struct {
		Groups map[string][]engine.Software `json:"groups"`
	}
	if err := c.Get(c, "/software?server="+id(n), &v); err != nil {
		return err
	}
	rows := [][]string{}
	for _, g := range []string{"php", "node", "python", "web", "database", "tools", "mail", "dns", "access", "other"} {
		for _, p := range v.Groups[g] {
			mark, extra := " ", ""
			if p.Installed {
				mark = "●"
			}
			if p.IonCube {
				extra = "ionCube"
			}
			if p.Version != "" {
				extra = p.Version
			}
			if !p.Installed && p.Why.EN != "" {
				mark, extra = "✕", p.Why.In(locale)
			}
			rows = append(rows, []string{mark, p.Name, p.Title, extra})
		}
	}
	return c.show(v.Groups, nil, rows)
}

func softwareInstall(c *cmd) error {
	n, err := c.server()
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/software/"+url.PathEscape(c.args[0])+"?server="+id(n), nil))
}

func softwareRemove(c *cmd) error {
	n, err := c.server()
	if err != nil {
		return err
	}
	return c.done(c.Post(c, "/software/"+url.PathEscape(c.args[0])+"/remove?server="+id(n), nil))
}

func firewall(c *cmd) error {
	n, err := c.server()
	if err != nil {
		return err
	}
	q := "?server=" + id(n)
	if len(c.args) > 0 && c.args[0] == "confirm" {
		return c.done(c.Post(c, "/security/confirm"+q, nil))
	}
	var v struct {
		Wall struct {
			Rules core.Firewall `json:"rules"`
			Trial bool          `json:"trial"`
			Bans  []engine.Ban  `json:"bans"`
		} `json:"wall"`
	}
	if err := c.Get(c, "/security"+q, &v); err != nil {
		return err
	}
	f := v.Wall.Rules
	if len(c.args) > 0 && (c.args[0] == "on" || c.args[0] == "off") {
		open := []string{}
		for _, p := range f.Open {
			s := strconv.Itoa(p.Number)
			if p.To > 0 {
				s += "-" + strconv.Itoa(p.To)
			}
			open = append(open, s+"/"+p.Proto+" "+p.Note)
		}
		return c.done(c.Post(c, "/security"+q, map[string]any{"on": c.args[0] == "on", "guard": f.Guard, "open": open, "block": f.Block, "trust": f.Trust}))
	}
	if len(c.args) > 0 {
		return say("on, off or confirm", "on, off ya da confirm")
	}
	rows := [][]string{{tr("firewall", "güvenlik duvarı"), map[bool]string{true: "● " + tr("on", "açık"), false: "○ " + tr("off", "kapalı")}[f.On]}}
	if v.Wall.Trial {
		rows = append(rows, []string{"▲", tr("on trial, keep it with: ", "denemede, kalıcı yapmak için: ") + brand.Bin + " firewall confirm"})
	}
	for _, p := range f.Open {
		rows = append(rows, []string{tr("open", "açık"), strconv.Itoa(p.Number) + "/" + p.Proto + " " + p.Note})
	}
	for _, b := range v.Wall.Bans {
		rows = append(rows, []string{tr("locked out", "engelli"), b.IP})
	}
	return c.show(v.Wall, nil, rows)
}

func firewallIP(what string) func(*cmd) error {
	return func(c *cmd) error {
		n, err := c.server()
		if err != nil {
			return err
		}
		return c.done(c.Post(c, "/security/"+what+"?server="+id(n), map[string]string{"ip": c.args[0]}))
	}
}

func tasks(c *cmd) error {
	var all []panel.Task
	if err := c.Get(c, "/tasks", &all); err != nil {
		return err
	}
	rows := [][]string{}
	for _, t := range all {
		mark := map[string]string{"running": "◐", "done": "●", "failed": "▲"}[t.State]
		note := ""
		if t.Error != nil {
			note = t.Error.In(locale)
		}
		if t.State == "running" && t.All > 0 {
			note = strconv.FormatInt(min(100*t.Done/t.All, 100), 10) + " %"
		}
		rows = append(rows, []string{mark, id(t.ID), when(t.Created), t.Title.In(locale), note})
	}
	return c.show(all, nil, rows)
}

func taskStop(c *cmd) error {
	n, err := strconv.ParseInt(c.args[0], 10, 64)
	if err != nil {
		return say("Say its number.", "Numarasını yazın.")
	}
	return c.done(c.Post(c, "/tasks/"+id(n)+"/stop", nil))
}

func raw(c *cmd) error {
	var in any
	if len(c.args) > 2 {
		if err := json.Unmarshal([]byte(c.args[2]), &in); err != nil {
			return err
		}
	}
	method := strings.ToUpper(c.args[0])
	if in == nil && method != http.MethodGet {
		in = struct{}{}
	}
	var out json.RawMessage
	if err := c.Do(c, method, "/"+strings.TrimPrefix(c.args[1], "/"), in, &out); err != nil {
		return err
	}
	fmt.Println(strings.TrimSpace(string(out)))
	return nil
}

// plus marks an account that has more than its package.
func plus(p panel.User) string {
	if s := panel.ExtraText(p.Extra, locale); s != "" {
		return " (" + s + ")"
	}
	return ""
}

func accountMore(c *cmd) error {
	p, err := c.person(c.args[0])
	if err != nil {
		return err
	}
	in, some := map[string]any{}, false
	for _, f := range panel.Fields {
		if !c.on(f.Key) {
			continue
		}
		n, err := f.Read(c.get(f.Key))
		if err != nil {
			return err
		}
		in[f.Key], some = n, true
	}
	for _, r := range panel.Switches {
		if c.on(r.Key) {
			in[r.Key], some = c.get(r.Key) != "off", true
		}
	}
	if some {
		return c.done(c.Post(c, "/customers/"+id(p.ID)+"/extra", in))
	}
	_, plans, err := c.people()
	if err != nil {
		return err
	}
	plan := core.Limits{}
	for _, x := range plans {
		if x.ID == p.Plan {
			plan = x.Limits
		}
	}
	rows := [][]string{}
	for _, f := range panel.Fields {
		more := "–"
		if n := f.Of(p.Extra); n > 0 {
			more = "+" + f.Show(n, locale)
		}
		rows = append(rows, []string{f.Title.In(locale), f.Show(f.Of(plan), locale), more, f.Show(f.Of(p.Limits), locale)})
	}
	return c.show(p, []string{"", tr("package", "paket"), tr("on top", "ek"), tr("together", "toplam")}, rows)
}
