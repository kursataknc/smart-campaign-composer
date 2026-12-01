package seeddata

// Static lists used by Generate. Turkish characters are deliberately common so
// SMS/email length and encoding limits are exercised with realistic data.

var firstNames = []string{
	"Ayşe", "Mehmet", "Fatma", "Mustafa", "Zeynep", "Ahmet", "Elif", "Hüseyin",
	"Şule", "Ömer", "Gülşen", "İbrahim", "Çağla", "Emre", "Büşra", "Yusuf",
	"Ceren", "Barış", "Gökçe", "Kemal", "Selin", "Burak", "Dilek", "Tuğba",
	"Özge", "Murat", "Ece", "Serkan", "Işıl", "Deniz", "Hakan", "Nazlı",
}

var lastNames = []string{
	"Yılmaz", "Kaya", "Demir", "Şahin", "Çelik", "Yıldız", "Yıldırım", "Öztürk",
	"Aydın", "Özdemir", "Arslan", "Doğan", "Kılıç", "Aslan", "Çetin", "Kara",
	"Koç", "Kurt", "Özkan", "Şimşek", "Polat", "Güneş", "Korkmaz", "Erdoğan",
	"Tekin", "Avcı", "Ünal", "Işık", "Bulut", "Taş",
}

type cityWeight struct {
	name   string
	weight int
}

// cities sum to 100. Istanbul/Ankara/Izmir are pinned; the other twelve share 48%.
var cities = []cityWeight{
	{"Istanbul", 30}, {"Ankara", 12}, {"Izmir", 10},
	{"Bursa", 4}, {"Antalya", 4}, {"Adana", 4}, {"Konya", 4},
	{"Gaziantep", 4}, {"Kayseri", 4}, {"Mersin", 4}, {"Eskisehir", 4},
	{"Trabzon", 4}, {"Samsun", 4}, {"Denizli", 4}, {"Diyarbakir", 4},
}

var categories = []string{
	"electronics", "fashion", "home", "beauty", "sports", "books", "toys", "grocery",
}
