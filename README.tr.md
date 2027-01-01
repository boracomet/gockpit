<p align="center"><img src="internal/web/static/logo.svg" width="130" alt="Küçük mavi bir uçak kullanan sincap"></p>
<h1 align="center">Gockpit</h1>
<p align="center">Uzman olmadan kendi sunucunuzu yönetin.<br>Web siteleri, veritabanları, e-posta ve yedekler için Go ile yazılmış ücretsiz barındırma paneli.</p>
<p align="center"><a href="https://gockpit.com/tr/#film"><b>▶ Tanıtım videosu</b></a> · <a href="https://gockpit.com/tr/">Web sitesi</a> · <a href="https://gockpit.com/tr/docs/">Dokümanlar</a> · <a href="https://github.com/boracomet/gockpit/releases/latest">İndir</a> · <a href="README.md">English</a></p>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/img/home-tr-dark.jpg">
  <img src="docs/img/home-tr.jpg" alt="Gockpit panelinden bir sayfa">
</picture>

## Sunucuya kurun

Debian 12 ya da 13, ya da Ubuntu 22.04 ya da 24.04 kurulu boş bir sunucu ve en az 1 GB bellek gerekir. E-posta da çalışacaksa 2 GB alın. root olarak:

```sh
curl -fsSLO https://github.com/boracomet/gockpit/releases/latest/download/install.sh
sh install.sh
```

Betik programın imzasını denetler, kurar, panelinizin adresini ve parolasını gösterir. Sonra [ilk web sitenizi oluşturun](https://gockpit.com/tr/docs/first-site/).

> [!NOTE]
> Bu erken bir sürüm. Gerçek siteleri taşımadan önce kaybetseniz üzülmeyeceğiniz bir sunucuda deneyin ve başka bir yerde yedek tutun.

## Neler var

- **Web siteleri:** PHP 5.6'dan 8.6'ya, Node.js, Python, Go, Ruby, Java, düz dosyalar ya da kapsayıcı. nginx, Apache ve OpenLiteSpeed birlikte ya da tek başına.
- **Tek tıkla 69 program:** WordPress'ten mağazalara, forumlara ve dosya depolarına. Güncellemeden önce yedek alınır, site yanıt vermezse eski hâli kendiliğinden geri gelir.
- **Veritabanları:** MariaDB, MySQL, PostgreSQL ve MongoDB yan yana; phpMyAdmin ya da Adminer ile.
- **E-posta**, yalnızca isterseniz: posta kutuları, spam süzgeci, tarayıcıda posta ve sizin için denetlenen DNS kayıtları.
- **Yedekler:** S3, SFTP, WebDAV, Google Cloud ya da Azure. Sunucudan çıkmadan şifrelenir. Her şeyi ya da tek dosyayı geri getirin.
- **Müşteriler ve bayiler:** paketler, sınırlar, kendi adları ve logoları.
- **Satış:** WHMCS, HostBill, Blesta, WISECP, FOSSBilling ve Clientexec modülleri, kendi mağazanız için kitaplıklar.
- **Güvenlik:** Her müşteri ayrı bir Linux kullanıcısıdır, her site kendi kapalı alanında çalışır. Geçiş anahtarları, iki adımlı giriş, güvenlik duvarı ve isterseniz VPN arkasında panel.
- **Birkaç sunucu** tek panelde; hesaplar aralarında taşınabilir.
- **Yapay zekâ:** Claude Code, Codex ve Cursor gibi programlar, yalnızca verdiğiniz haklarla size yardım eder.

cPanel, Plesk, CyberPanel ya da CloudPanel'den mi geliyorsunuz? Gockpit [sitelerinizi getirir](https://gockpit.com/tr/docs/moving/).

İngilizce, Türkçe, Almanca ve İspanyolca konuşur. Her şey tarayıcıda, terminalde ve tek tek komutlarla çalışır:

```sh
gockpit               # terminal görünümü
gockpit help          # bütün komutlar
gockpit doctor        # sorunları bulur ve nasıl onarılacağını söyler
gockpit update        # en yeni sürüm; yanıt vermezse eskisi geri gelir
gockpit uninstall     # paneli kaldırır, web siteleri kalır
```

## Panelden görüntüler

<table>
<tr>
<td width="50%" valign="top"><a href="docs/img/apps-tr.jpg"><img src="docs/img/apps-tr.jpg" alt="Gockpit Apps"></a><br><b>Gockpit Apps</b><br>Tek tıkla 69 program; her indirme denetlenir</td>
<td width="50%" valign="top"><a href="docs/img/site-tr.jpg"><img src="docs/img/site-tr.jpg" alt="Bir web sitesi"></a><br><b>Bir web sitesi</b><br>Sertifika, PHP, kurallar, hız, Git, yedekler ve günlükler tek sayfada</td>
</tr>
<tr>
<td width="50%" valign="top"><a href="docs/img/files-tr.jpg"><img src="docs/img/files-tr.jpg" alt="Dosyalar"></a><br><b>Dosyalar</b><br>Yan yana iki pencere, her birinde ayrı bir site</td>
<td width="50%" valign="top"><a href="docs/img/databases-tr.jpg"><img src="docs/img/databases-tr.jpg" alt="Veritabanları"></a><br><b>Veritabanları</b><br>MariaDB, MySQL, PostgreSQL ve MongoDB, yanlarında Redis</td>
</tr>
<tr>
<td width="50%" valign="top"><a href="docs/img/server-tr.jpg"><img src="docs/img/server-tr.jpg" alt="Bir sunucu"></a><br><b>Bir sunucu</b><br>Yükü ve sitelerin önünde nginx, Apache ya da LiteSpeed</td>
<td width="50%" valign="top"><a href="docs/img/customers-tr.jpg"><img src="docs/img/customers-tr.jpg" alt="Hesaplar"></a><br><b>Hesaplar</b><br>Müşteriler, bayiler ve her birinin gördüğü</td>
</tr>
<tr>
<td width="50%" valign="top"><a href="docs/img/orders-tr.jpg"><img src="docs/img/orders-tr.jpg" alt="Siparişler"></a><br><b>Siparişler</b><br>Mağazanız satar, panel kurar</td>
<td width="50%" valign="top"><a href="docs/img/ai-tr.jpg"><img src="docs/img/ai-tr.jpg" alt="Yapay zekâ"></a><br><b>Yapay zekâ</b><br>Yalnızca baksın ya da değiştirsin</td>
</tr>
</table>

## Sayfaların üç düzeni

Herkes kendi hesabında birini seçer. cPanel ya da Plesk kullanmış olan, aradığını alıştığı yerde bulur.

<table>
<tr>
<td width="33%" align="center"><a href="docs/img/home-tr.jpg"><img src="docs/img/home-tr.jpg" alt="Gockpit"></a><br><b>Gockpit</b></td>
<td width="33%" align="center"><a href="docs/img/cpanel-tr.jpg"><img src="docs/img/cpanel-tr.jpg" alt="cPanel gibi"></a><br><b>cPanel gibi</b></td>
<td width="33%" align="center"><a href="docs/img/plesk-tr.jpg"><img src="docs/img/plesk-tr.jpg" alt="Plesk gibi"></a><br><b>Plesk gibi</b></td>
</tr>
</table>

## Ne kadar bellek kullanır

Gockpit kurulu boş bir sunucu **Linux dahil 256 MB** kullanır. Bunun yaklaşık 50 MB'ı Gockpit ve nginx'tir. Veritabanı ve e-posta ekledikçe bunun üstüne gelir. [Nasıl ölçüldüğü ve diğer paneller](https://gockpit.com/tr/docs/memory/).

## Ne eksik, neyi henüz kimse denemedi

Hazır olan ve olmayan her şey [docs/features.md](docs/features.md) dosyasında (İngilizce). Şunlar gerçek hizmetle değil, yerine geçen deneme programlarıyla sınandı: satış yazılımları, Cloudflare hesapları, Google ile giriş, Google Cloud ve Azure'a yedek. LiteSpeed Enterprise hiç denenmedi. Birini kullanırsanız [nasıl gittiğini yazın](https://github.com/boracomet/gockpit/issues).

## Nasıl yapıldı

Tek dosyada iki program. **Panel** insanların gördüğü kısımdır; yetkisiz bir kullanıcıyla çalışır ve hiçbir komut çalıştırmaz. **Motor** root olarak çalışır, yalnızca belirli işlemleri bilir ve gelen her değeri kendisi denetler. Başka sunucular, iki tarafın da birbirinin anahtarını bildiği TLS ile bağlanır.

Bir güvenlik açığı mı buldunuz? Lütfen [herkese açık yazmadan bildirin](SECURITY.md).

## Geliştirme

```sh
go run ./cmd/preview                       # örnek verilerle sayfalar, http://localhost:8099
scripts/ci.sh                              # biçim, denetimler, testler, derleme
scripts/lab/up.sh lab debian:12            # kapsayıcıda gerçek, boş bir sunucu
docker exec lab bash /root/lab/check.sh    # paneli oraya kurar ve kullanır
scripts/ci.sh real debian:13 ubuntu:24.04  # aynısı birkaç sistemde, her şeyle
```

## Lisans

[Apache Lisansı 2.0](LICENSE) ile özgür yazılım. Başkalarından gelenler [NOTICE](NOTICE) dosyasında yazar. Gockpit'in cPanel, Plesk ya da burada adı geçen diğer ürünlerle bir bağı yoktur.
