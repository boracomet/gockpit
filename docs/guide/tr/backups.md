---
title: Yedekler ve geri yükleme
short: Yedekler
description: Yedekler nereye gider, tek dosya ya da her şey nasıl geri gelir ve sunucu tamamen kaybolursa ne yapılır.
---
## Yedekte ne var

Bir hesabın her şeyi birlikte: siteler, veritabanları, posta kutuları, DNS, zamanlanmış işler ve ayarlar. Yedekler sunucudan çıkmadan şifrelenir. İlkinden sonra yalnızca değişenler gider.

## Sunucudan uzakta bir yer seçin

Aynı diskteki yedek, sunucuyla birlikte kaybolur. **Yedekler**'de **Yerler ve zamanlar**'ı açıp bir yer ekleyin:

- S3 ve S3 bilen her depo, örneğin Backblaze B2
- SFTP ya da WebDAV, örneğin evdeki depolama cihazınız
- Google Cloud ya da Azure

Panel, yeri kaydetmeden önce oraya küçük bir dosya gönderip geri alır. Google Cloud ve Azure gerçek hizmetle henüz denenmedi.

Zamanları ve kaç yedeğin kalacağını seçin. Bayiler ve müşteriler, paketleri izin veriyorsa kendi yerlerini ekleyebilir.

## Bir şeyi geri getirin

Yedeği açıp seçin: her şey, tek site, bir veritabanı, bir posta kutusu ya da tek dosya. Komut satırında:

```
gockpit backups HESAP
gockpit restore example.com latest --yes
```

Şu anki iletiler kalır, eksik olanlar eklenir. Silinmiş bir hesap da yedekleri durduğu sürece geri gelebilir.

## Sunucu kaybolursa

Bunun için panel kendi yedeğini alır: hesaplar, ayarlar ve anahtarlar tek dosyada, parolayla kilitli. Bu parolayı şimdi **Yerler ve zamanlar** altında oluşturun ve sunucunun dışında saklayın. **O olmadan diğer yedekleri kimse açamaz; ne siz ne de biz.**

Yeni sunucuda, panelin yedek dosyası yanınızdayken:

```
gockpit restore panel-yedek-dosyasi --yes
gockpit restore all
```

İlk satır parolayı sorar ve paneli geri getirir. Kurulumun önceden açtığı panel kenara alınır. İkinci satır her hesabı en yeni yedeğinden geri getirir. Dosya S3'te ya da bir SFTP sunucusunda mı? Oradan nasıl alınacağını `gockpit restore --help` gösterir.

Sonra alan adlarınızı yeni adrese yönlendirin.

## Deneyin

Hiç açılmamış bir yedek yalnızca umuttur. Arada bir tek dosya geri getirip bakın.
