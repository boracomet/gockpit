---
title: Alan adları, DNS ve sertifikalar
short: Alan adları
description: Alan adını sunucunuza yönlendirin, DNS'i burada ya da başka yerde tutun. Sertifikalar kendiliğinden gelir.
---
## İki yol var

**DNS, alan adını aldığınız yerde kalır.** Kolay yol budur. Orada bir iki kayıt eklersiniz.

**DNS sunucunuza taşınır.** O zaman bütün kayıtları panel yazar, e-posta için olanları da. İki ad sunucusu gerekir.

## Kolay yol

Alan adını aldığınız yerde şu kayıtları ekleyin. Kendi sunucunuzun adresini yazın:

| Ad | Tür | Değer |
|---|---|---|
| `@` | A | 203.0.113.10 |
| `www` | A | 203.0.113.10 |

Sunucunuzun IPv6 adresi var mı? Aynı ikisini `AAAA` türüyle de ekleyin. IPv6 adresi yoksa eklemeyin; yoksa bazı ziyaretçiler siteye ulaşamaz.

## DNS sunucunuzda olsun

1. **Ayarlar**'da **Ad sunucuları**'nı açıp iki ad girin, örneğin `ns1.example.com` ve `ns2.example.com`.
2. **Alan adları**'nı açıp alan adını ekleyin. Alışılmış kayıtlar hemen gelir.
3. Bu iki adı, alan adını aldığınız yerde girin.

Alan adının başka yerde kayıtları mı var? **Kayıt aktar**, şu an yanıt veren ad sunucularına sorar ve önce bir liste gösterir.

İkinci bir sunucu da yanıt verirse, birincisi kapalıyken alan adlarınız çalışmayı sürdürür. **İkinci ad sunucusu** altında bu panelin başka bir sunucusu tek tıkla bu işi alır.

## Sertifikalar

Let's Encrypt'ten gelir, ücretsizdir ve kendini yeniler. Açmanız gereken bir şey yoktur. Sertifika gelmiyorsa ad genellikle henüz bu sunucuya gitmiyordur. Sertifika sayfası neyin yanlış olduğunu söyler; oradan ya da komutla yeniden deneyebilirsiniz:

```
gockpit ssl example.com
```

Kendi sertifikanızı da kullanabilirsiniz. Bir alan adının altındaki bütün adlar için sertifika (`*.example.com`) almak istiyorsanız DNS burada ya da bağlı bir Cloudflare hesabında olmalı.

## Cloudflare

Hesabınızı **Cloudflare** altında bir API anahtarıyla bağlayın. Panel o zaman kayıtları orada oluşturur, önbelleği temizler ve saldırı modunu açar. Günlüklerde ziyaretçilerin gerçek adresi kalır.

> Bu bölüm Cloudflare'in yerine geçen bir deneme sunucusuyla sınandı, gerçek bir hesapla henüz denenmedi.
