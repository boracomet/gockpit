---
title: Barındırma satışı: WHMCS, HostBill, API ve SDK
short: Satış
description: WHMCS, HostBill, Blesta, WISECP, FOSSBilling, Clientexec ya da kendi mağazanızı bağlayın. Sipariş gelince hesap kendiliğinden kurulur.
---
Siparişi ve parayı mağazanız alır. Hesabı, siteyi ve istenirse WordPress gibi bir programı panel kurar. Müşteri, paneli mağazanızdan tek tıkla açar.

## Mağaza bağlayın

1. **Siparişler**'i açıp **Mağaza bağla**'ya basın. Panelin adresini, portu ve bir uygulama parolası alırsınız. Bu parola yalnızca siparişleri açar.
2. **Modüller ve kitaplıklar** altından mağazanızın modülünü indirin ve orada açın. Rehberi içindedir.
3. Üç değeri mağazaya girip deneme düğmesine basın.
4. Mağazanızdaki her ürünü panelin bir paketine bağlayın.

WHMCS, HostBill, Blesta, WISECP, FOSSBilling ve Clientexec için modül var.

> Her modül gerçek bir panelle denendi. Satış yazılımlarının kendisi lisans istediği için yerlerine deneme programları kullanıldı. Satışa başlamadan önce bir deneme siparişi verin.

## Siparişe ne olur

| Mağazada | Panelde |
|---|---|
| ödendi | hesap, site ve program kurulur |
| fatura gecikti | hesap duraklatılır |
| sonradan ödendi | yeniden açılır |
| başka paket | sınırlar değişir |
| iptal edildi | hesap silinir, yedekleri kalır |

## Kendi mağazanız

PHP, Node.js, Python ve Go için kitaplık var; her biri tek dosya ve başka paket istemez:

```
const shop = new Shop({ host, password })

await shop.make({
  order:   'A-1042',
  email:   'ada@example.com',
  package: 'Starter',
  domain:  'shop.example',
  app:     'wordpress',
})

res.redirect(await shop.link('A-1042'))
```

Aynı sipariş numarası hiçbir şeyi iki kez kurmaz. Bağlantı koparsa çağrıyı çekinmeden yineleyin.

## Kitaplık olmadan

Her adım, JSON ile bir istektir:

```
curl https://panel.example.com:8443/api/show_order \
  -H "Authorization: Bearer gp_…" \
  -H "Content-Type: application/json" \
  -d '{"order": "A-1042"}'
```

| Ad | Ne yapar |
|---|---|
| `order_choices` | seçilebilecek paketler, programlar ve sunucular |
| `make_order` | hesabı, siteyi ve programı kurar |
| `show_order`, `list_orders` | durumu ve ne kadar kullandığı |
| `change_order` | paket, parola, e-posta, ad |
| `give_order_more` | paketin üstüne ek |
| `pause_order`, `remove_order` | duraklat, yeniden aç, sil |
| `order_link` | iki dakika içinde bir kez giriş yaptıran adres |

Uygulama parolasıyla `GET /api`, bütün alanları OpenAPI olarak anlatır.
