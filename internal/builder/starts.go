package builder

import (
	"github.com/boracomet/gockpit/internal/core"
)

// Start is something to begin with. Its words are examples somebody writes over.
type Start struct {
	Name  string    `json:"name"`
	Title core.Text `json:"title"`
	Note  core.Text `json:"note"`
	look  string
	font  string
	make  func(t func(en, tr string) string) []Page
}

var Starts = []Start{
	{"business", core.T("A business", "Bir işletme"), core.T("What you do, questions and how to reach you.", "Ne yaptığınız, sorular ve size nasıl ulaşılacağı."), "sea", "plain", func(t func(en, tr string) string) []Page {
		return []Page{
			{Title: t("Start", "Ana sayfa"), Parts: []Part{
				{Kind: "top", Title: t("Say in one sentence what you do", "Ne yaptığınızı tek cümleyle söyleyin"), Text: t("And in a second one for whom. Visitors decide within seconds whether they stay.", "İkinci cümlede kimin için yaptığınızı. Ziyaretçi kalıp kalmayacağına saniyeler içinde karar verir."), Button: t("Write to us", "Bize yazın"), Link: "contact.html"},
				{Kind: "cards", Title: t("What we do", "Neler yapıyoruz"), Tint: true, Items: []Item{
					{Title: t("First service", "Birinci hizmet"), Text: t("What somebody gets, in simple words.", "Müşterinin ne elde ettiği, sade kelimelerle.")},
					{Title: t("Second service", "İkinci hizmet"), Text: t("How it works and how long it takes.", "Nasıl olduğu ve ne kadar sürdüğü.")},
					{Title: t("Third service", "Üçüncü hizmet"), Text: t("What makes it different here.", "Burada neyin farklı olduğu.")}}},
				{Kind: "questions", Title: t("Often asked", "Sık sorulanlar"), Items: []Item{
					{Title: t("How do we begin?", "Nasıl başlıyoruz?"), Text: t("Write here what happens after the first message.", "İlk mesajdan sonra ne olduğunu buraya yazın.")},
					{Title: t("What does it cost?", "Ne kadar tutar?"), Text: t("A range is better than nothing.", "Bir aralık vermek, hiç yazmamaktan iyidir.")}}}}},
			contact(t)}
	}},
	{"restaurant", core.T("A café or restaurant", "Bir kafe ya da restoran"), core.T("Menu with prices, hours and address.", "Fiyatlı menü, saatler ve adres."), "clay", "mixed", func(t func(en, tr string) string) []Page {
		return []Page{
			{Title: t("Start", "Ana sayfa"), Parts: []Part{
				{Kind: "top", Title: t("Fresh from the oven, every morning", "Her sabah fırından taze"), Text: t("Say where you are and what people come for.", "Nerede olduğunuzu ve insanların ne için geldiğini yazın."), Button: t("Look at the menu", "Menüye bakın"), Link: "menu.html"},
				{Kind: "text", Title: t("About us", "Hakkımızda"), Tint: true, Text: t("Two or three sentences about how it began are enough.", "Nasıl başladığını anlatan iki üç cümle yeter.")}}},
			{Slug: "menu", Title: t("Menu", "Menü"), Parts: []Part{
				{Kind: "prices", Title: t("Hot drinks", "Sıcak içecekler"), Items: []Item{{Title: t("Coffee", "Kahve"), Text: t("Small or large", "Küçük ya da büyük"), Price: "3.50"}, {Title: t("Tea", "Çay"), Price: "2.00"}}},
				{Kind: "prices", Title: t("To eat", "Yiyecekler"), Tint: true, Items: []Item{{Title: t("Cake of the day", "Günün pastası"), Price: "4.50"}, {Title: t("Breakfast", "Kahvaltı"), Text: t("Until noon", "Öğlene kadar"), Price: "9.00"}}}}},
			contact(t)}
	}},
	{"work", core.T("My work", "Çalışmalarım"), core.T("For photographers, designers and craftspeople.", "Fotoğrafçılar, tasarımcılar ve zanaatkârlar için."), "stone", "plain", func(t func(en, tr string) string) []Page {
		return []Page{
			{Title: t("Start", "Ana sayfa"), Parts: []Part{
				{Kind: "top", Title: t("Your name, and what you make", "Adınız ve ne yaptığınız"), Text: t("One sentence about how you work.", "Nasıl çalıştığınızı anlatan bir cümle.")},
				{Kind: "gallery", Title: t("Selected work", "Seçilmiş işler"), Text: t("Upload your pictures first, then choose them here.", "Önce görsellerinizi yükleyin, sonra burada seçin.")},
				{Kind: "words", Title: t("What others say", "Başkaları ne diyor"), Tint: true, Items: []Item{{Title: t("Name of a customer", "Bir müşterinin adı"), Text: t("Ask somebody for two sentences about the work with you.", "Birinden sizinle çalışmak üzerine iki cümle isteyin.")}}}}},
			contact(t)}
	}},
	{"event", core.T("An event", "Bir etkinlik"), core.T("When, where and what happens.", "Ne zaman, nerede ve neler olacağı."), "rose", "mixed", func(t func(en, tr string) string) []Page {
		return []Page{{Title: t("Start", "Ana sayfa"), Parts: []Part{
			{Kind: "top", Title: t("Name of the event", "Etkinliğin adı"), Text: t("Day, hour and place", "Gün, saat ve yer")},
			{Kind: "prices", Title: t("Programme", "Program"), Tint: true, Items: []Item{{Title: t("Doors open", "Kapılar açılır"), Price: "18:00"}, {Title: t("It begins", "Başlangıç"), Price: "19:00"}}},
			{Kind: "contact", Title: t("How to get there", "Nasıl gelinir"), Items: []Item{{Title: t("Address", "Adres"), Text: t("Street and number\nCity", "Sokak ve numara\nŞehir")}}}}}}
	}},
	{"soon", core.T("Coming soon", "Yakında"), core.T("One page until the rest is ready.", "Gerisi hazır olana kadar tek sayfa."), "night", "round", func(t func(en, tr string) string) []Page {
		return []Page{{Title: t("Soon", "Yakında"), Parts: []Part{
			{Kind: "top", Title: t("Something new is on its way", "Yeni bir şey yolda"), Text: t("Say in a sentence what it will be.", "Ne olacağını bir cümleyle söyleyin.")}}}}
	}},
	{"empty", core.T("An empty page", "Boş bir sayfa"), core.T("You put it together yourself.", "Kendiniz kurarsınız."), "sea", "plain", func(t func(en, tr string) string) []Page {
		return []Page{{Title: t("Start", "Ana sayfa")}}
	}},
}

func contact(t func(en, tr string) string) Page {
	return Page{Slug: "contact", Title: t("Contact", "İletişim"), Parts: []Part{{Kind: "contact", Title: t("How to reach us", "Bize ulaşın"), Items: []Item{
		{Title: t("Phone", "Telefon"), Text: "+90 212 000 00 00"}, {Title: t("E-mail", "E-posta"), Text: "info@example.com"},
		{Title: t("Address", "Adres"), Text: t("Street and number\nCity", "Sokak ve numara\nŞehir")}, {Title: t("Hours", "Saatler"), Text: t("Monday to Friday, 9 to 18", "Pazartesi–Cuma, 9–18")}}}}}
}

// Begin makes a new site in the language of whoever begins.
func Begin(start, name, locale string) (*Site, error) {
	for _, x := range Starts {
		if x.Name == start {
			s := &Site{Name: name, Lang: locale, Look: x.look, Font: x.font, Pages: x.make(func(en, tr string) string { return core.T(en, tr).In(locale) })}
			return s, s.Fix()
		}
	}
	return nil, core.Bad("start", core.T("Choose something to begin with.", "Başlangıç için birini seçin."))
}
