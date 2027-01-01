---
title: Dosyalar, SFTP ve terminal
short: Dosyalar
description: İki pencereli dosya yöneticisi, silinenleri 30 gün saklayan çöp kutusu, SFTP, FTP, Git ve tarayıcıda terminal.
---
## Tarayıcıda

**Dosyalar**'ı açın. Dosya ve klasörleri sayfaya sürükleyin. Büyük yüklemeler bağlantı kesilse de kaldığı yerden sürer.

- Yan yana iki pencere, her birinde ayrı site. Birinden diğerine sürükleyin.
- Ada ya da içindeki metne göre arama.
- Arşivler: zip ve tar.gz oluşturulur ve açılır. Önce içine bakabilirsiniz.
- Renkli düzenleyici. PHP ve JSON'u kaydetmeden önce denetler.
- Sildikleriniz çöp kutusunda 30 gün bekler.

## Bilgisayarınızdaki programla

FileZilla, WinSCP ya da VS Code ile SFTP kullanın. **Dosya erişimi**'ni açıp parola belirleyin ya da SSH anahtarı ekleyin. Sunucu, port ve kullanıcı da orada yazar.

FTP yalnızca eski programlar içindir. Her kişiye tek klasör için ayrı hesap verin.

## Git ile

Sitenin sayfasında deponun adresini girin. Depo özelse panelin gösterdiği anahtarı deploy key olarak ekleyin. Webhook'u da eklerseniz her push siteyi günceller:

```
gockpit deploy example.com
```

## Terminal

Menüden ya da bir siteden **Terminal**'i açın. Komutlar bu hesabın hakları ve sınırlarıyla çalışır, hiçbir zaman root olarak değil. Telefonda da çalışır.

Müşteri bunu yalnızca paketi izin veriyorsa görür.

## Zamanlanmış işler

**Zamanlama** altında komutlar kendiliğinden çalışır, örneğin her gece üçte:

```
gockpit cron add example.com "0 3 * * *" "php artisan backup"
```
