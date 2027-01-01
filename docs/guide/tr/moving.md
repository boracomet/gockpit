---
title: Başka panelden taşının
short: Taşınma
description: cPanel, Plesk, CyberPanel, CloudPanel ya da panelsiz bir sunucudan siteleri, veritabanlarını ve posta kutularını getirin.
---
Gockpit önce ne bulduğunu ve nelerin gelemeyeceğini gösterir. Siz onaylamadan hiçbir şey olmaz. Eski sunucuda hiçbir şey değişmez.

> Aktarma, diğer panellerin herkese açık belgelerine göre yazıldı ve deneme için hazırlanmış arşivlerle sınandı. Gerçek bir sunucunun arşiviyle henüz denenmedi. Önce tek siteyle deneyin ve her şey çalışana kadar eski sunucuyu kapatmayın.

## cPanel, Plesk ya da CyberPanel'den

1. Eski panelde tam yedek alın. cPanel: **Backup** bölümünde **Download a Full Account Backup**. Plesk: **Backup & Restore**, tek dosya olarak. CyberPanel: **Create Backup**.
2. Gockpit'te **Web siteleri**'ni açın ve başka yerden site getirmeyi seçin. Dosyayı gösterin.
3. Listeye bakın: siteler, veritabanları, postalarıyla posta kutuları, DNS, zamanlanmış işler ve FTP hesapları.
4. Hangi hesaba gideceğini seçin ya da ondan yeni bir müşteri oluşturun. Sonra başlatın.

Parolaların çoğu da gelir. Gelmeyenleri liste tek tek söyler.

## CloudPanel'den ve diğer her yerden

Panel eski sunucuya SFTP ya da FTP ile girer ve bir sitenin klasörünü kopyalar. Veritabanının SQL dökümünü siz eklersiniz:

```
gockpit import from sftp old.example.com /home/shop/htdocs/shop.example.com --domain shop.example.com --login shop
gockpit import database shop.sql
gockpit import start
```

## Panelsiz nginx ya da Apache'den

Gockpit web sunucusunun ayarlarını okur ve aynı siteleri kurar. Neyin aynı kaldığını, neyin biraz değiştiğini ve neyin dışarıda kaldığını satır satır görürsünüz.

```
gockpit takeover
```

`--yes` eklemezseniz yalnızca listeyi gösterir. Veritabanları bu yolla gelmez.

## .htaccess kuralları

nginx ile de çalışır. Panel kuralları çevirir ve dosya değişince onu izler. Tek bir dosyayı da çevirebilirsiniz:

```
gockpit convert .htaccess
```

## Alan adını en son değiştirin

Alan adı hâlâ eski sunucuya giderken siteye önce burada bakın. Her şey doğruysa `A` kaydını değiştirin. Ziyaretçiler birkaç dakika ile birkaç saat içinde buraya geçer.
