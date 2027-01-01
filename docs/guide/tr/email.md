---
title: Kendi alan adınızla e-posta
short: E-posta
description: Posta kutusu açın, telefonu ayarlayın ve iletilerinizin spam klasörüne düşmemesi için gereken DNS kayıtlarını ekleyin.
---
## E-postayı açın

1. **E-posta**'yı açıp **Alan adı ekle**'ye basın. E-posta programları ilk seferde kurulur.
2. **Yeni posta kutusu**'na basın, bir ad ve parola seçin.
3. **DNS ve sertifika**'yı açıp gösterdiği kayıtları ekleyin. DNS bu sunucudaysa tek tık yeter.

E-posta bellek ister: sunucuda 2 GB olsun.

## Kayıtlar neden önemli

| Kayıt | Ne söyler |
|---|---|
| MX | alan adınıza gelen iletiler nereye gider |
| SPF | onun adına hangi sunucular gönderebilir |
| DKIM | ileti yolda değiştirilmedi |
| DMARC | alıcı, sahte iletilere ne yapsın |

Bunlar olmadan birçok alıcı iletilerinizi çöpe atar. **Denetle**, hangisinin eksik olduğunu söyler.

Bir kaydı da sunucuyu aldığınız firma ayarlar: sunucu adresinizin ters adı (PTR). **Ayarlar**'da sunucuya verdiğiniz adla aynı olmalı. Bazı firmalar 25 numaralı portu da kapatır; o zaman hiçbir ileti çıkmaz. Açmalarını isteyin ya da iletileri başka bir e-posta sunucusundan gönderin: panel bunu bütün iletiler ya da tek alan adı için yapabilir.

## Telefon ve bilgisayar

Her posta kutusunun iPhone, iPad ve Mac'i tek dokunuşla ayarlayan bir sayfası vardır. Thunderbird ve Outlook ayarları kendisi bulur. Elle yazmak için:

| | Sunucu | Port |
|---|---|---|
| Alma (IMAP) | `mail.example.com` | 993 |
| Gönderme (SMTP) | `mail.example.com` | 465 |

Kullanıcı adı, adresin tamamıdır. Takvim ve kişiler de aynı adres ve parolayla çalışır.

## Tarayıcıda

Posta kutusunda **Aç**'a basın. Hesabın sahibi bunun için ikinci bir parola girmez.

## Spam, süzgeçler ve listeler

Bir alan adı ya da posta kutusu için süzgecin ne kadar sıkı olacağını, kimin hiçbir zaman ya da her zaman spam sayılacağını söyleyin. Süzgeç, spam klasörüne taşıdıklarınızdan öğrenir. Yönlendirme, otomatik yanıt, her şeyi toplayan adres ve posta listeleri de var.

## İletiye ne oldu?

```
gockpit mail trace biri@example.com
```

İletinin gidip gitmediğini, bekleyip beklemediğini ya da neden reddedildiğini gösterir.

## Posta kutusunu getirin

Panel, eski firmanızdaki bütün iletileri alır. Son güne kadar yineleyebilirsiniz, hiçbir ileti iki kez gelmez:

```
gockpit mail fetch info@example.com --host imap.old.example --password '…'
```
