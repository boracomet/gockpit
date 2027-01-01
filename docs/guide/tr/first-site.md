---
title: İlk web siteniz
short: İlk site
description: İki yanıtla bir web sitesi: adı ve üzerinde çalışacağı şey. PHP, WordPress, Node.js, Python, düz dosyalar ya da kapsayıcı.
---
## Oluşturun

**Web siteleri**'ni açıp **Yeni web sitesi**'ne basın. İki yanıt yeter: sitenin adı ve üzerinde çalışacağı şey.

| Seçenek | Ne için |
|---|---|
| PHP | WordPress, Laravel, mağazalar ve hazır sitelerin çoğu. 5.6'dan 8.6'ya kadar sürümler, gerekirse ionCube ile. |
| Node.js | Next.js, Express ve diğer JavaScript programları |
| Python | Django, FastAPI, Flask |
| Düz dosyalar | Program olmadan HTML, CSS ve resimler |
| Yönlendirme | Ziyaretçi sizin alan adınızda kalır, başka adresin gösterdiğini görür. |
| Kapsayıcı | Docker'daki gibi hazır programlar, ama Docker olmadan |
| Başka program | Go, Ruby, Java, .NET ya da port dinleyen her şey |

Sunucuda eksik olan o anda kurulur. Önceden bir şey hazırlamanız gerekmez.

## Alan adını siteye yönlendirin

Alan adı sunucunuzu bilmeli. Alan adını aldığınız yerde, sunucunuzun adresiyle `A` türünde bir kayıt ekleyin. [Alan adları](domains.md) bunu adım adım gösterir.

Ad buraya gelir gelmez site Let's Encrypt'ten sertifika alır ve https ile açılır. Sertifika kendini yeniler.

Henüz alan adınız yok mu? Sitenin sayfası Cloudflare'de bir test adresi açabilir. Hesap gerekmez ve adres kendiliğinden kapanır.

## WordPress ya da başka bir program kurun

Programı siteyi oluştururken seçin ya da sonra **Gockpit Apps**'i açın. 69 ücretsiz program var: blog, mağaza, forum, dosya deposu, istatistik ve daha fazlası. Her indirme kullanılmadan önce denetlenir.

**Programlarım** sayfasında yeni sürüm olup olmadığını görürsünüz. Güncellemeden önce yedek alınır. Site sonrasında yanıt vermezse eski hâli kendiliğinden geri gelir.

## Kendi dosyalarınızı getirin

- Tarayıcıda **Dosyalar**: dosya ve klasörleri içine sürükleyin ya da orada bir arşiv açın.
- **SFTP**: nasıl girileceği [Dosyalar](files.md) sayfasında.
- **Git**: sitenin sayfasında deponuzun adresini girin. Webhook ekleyince her push siteyi günceller.

Ziyaretçilerin gördüğü klasör genellikle `public` klasörüdür. Dosya yöneticisi orada açılır.

## Kendi programınızı çalıştırın

Node.js, Python ve diğer programlar bir başlatma komutu ister, örneğin:

```
npm start
```

Panel, programınıza hangi portu dinleyeceğini `$PORT` ile söyler. Program durursa yeniden başlatılır. Yazdıkları sitenin günlüğünde durur.

## Kapsayıcı çalıştırın

Kapsayıcıyı seçin, `nginx:1.29` gibi bir imaj girin ve hangi klasörleri saklayabileceğini söyleyin. Yanında beş kapsayıcı daha durabilir; hazır imajlı bir compose dosyasından da gelebilirler. Yeni imaj yanıt vermezse eskisi geri gelir.
