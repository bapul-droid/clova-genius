package main

// SurahInfo holds compact metadata for one of the 114 surahs of the Al-Qur'an.
type SurahInfo struct {
	Number     int      `json:"number"`
	Name       string   `json:"name"`       // Indonesian/Latin canonical name
	ArabicName string   `json:"arabic"`     // Arabic name
	MeaningID  string   `json:"meaning_id"` // Indonesian meaning
	Ayahs      int      `json:"ayahs"`
	Revelation string   `json:"revelation"` // Makkiyah / Madaniyah
	Aliases    []string `json:"aliases,omitempty"`
}

// QariInfo describes a legal, stable streaming MP3 reciter (no audio stored on NAND).
type QariInfo struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Style   string `json:"style"`
	BaseURL string `json:"base_url"` // ends with '/'; filename is %03d.mp3
	Source  string `json:"source"`
}

// QuranRadioStation describes a verified legal public 24-hour live Al-Quran MP3 stream (MP3Quran.net).
type QuranRadioStation struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Reciter string   `json:"reciter"`
	Style   string   `json:"style"`
	URL     string   `json:"url"`
	Source  string   `json:"source"`
	Aliases []string `json:"aliases,omitempty"`
}

var quranRadioStations = []QuranRadioStation{
	{
		ID:      "quran_main",
		Name:    "Radio Al-Quran Utama 24 Jam",
		Reciter: "Multi Qari (MP3Quran)",
		Style:   "24 Jam Live",
		URL:     "https://backup.qurango.net/radio/mix",
		Source:  "MP3Quran.net",
		Aliases: []string{"utama", "main", "mix", "radio quran", "radio al quran", "radio alquran", "alquran 24 jam", "murottal 24 jam", "24 jam"},
	},
	{
		ID:      "quran_alafasy",
		Name:    "Radio Mishary Alafasy 24 Jam",
		Reciter: "Mishary Rashid Alafasy",
		Style:   "Murattal 24 Jam",
		URL:     "https://backup.qurango.net/radio/mishary_alafasi",
		Source:  "MP3Quran.net",
		Aliases: []string{"mishary", "alafasy", "alafasi", "misyari", "rashid"},
	},
	{
		ID:      "quran_abdulbasit",
		Name:    "Radio Abdul Basit Murattal 24 Jam",
		Reciter: "Abdul Basit Abdus Samad",
		Style:   "Murattal 24 Jam",
		URL:     "https://backup.qurango.net/radio/abdulbasit_abdulsamad",
		Source:  "MP3Quran.net",
		Aliases: []string{"abdul basit", "abdulbasit", "basit", "abdus samad"},
	},
	{
		ID:      "quran_abdulbasit_mujawwad",
		Name:    "Radio Abdul Basit Mujawwad 24 Jam",
		Reciter: "Abdul Basit Abdus Samad",
		Style:   "Mujawwad 24 Jam",
		URL:     "https://backup.qurango.net/radio/abdulbasit_abdulsamad_mojawwad",
		Source:  "MP3Quran.net",
		Aliases: []string{"mujawwad", "mojawwad", "abdul basit mujawwad", "basit mujawwad"},
	},
	{
		ID:      "quran_maher",
		Name:    "Radio Maher Al-Muaiqly 24 Jam",
		Reciter: "Maher Al-Muaiqly",
		Style:   "Murattal 24 Jam",
		URL:     "https://backup.qurango.net/radio/maher",
		Source:  "MP3Quran.net",
		Aliases: []string{"maher", "muaiqly", "meaqli", "al muaiqly"},
	},
	{
		ID:      "quran_ghamdi",
		Name:    "Radio Saad Al-Ghamdi 24 Jam",
		Reciter: "Saad Al-Ghamdi",
		Style:   "Murattal 24 Jam",
		URL:     "https://backup.qurango.net/radio/saad_alghamdi",
		Source:  "MP3Quran.net",
		Aliases: []string{"saad", "ghamdi", "al ghamdi", "alghamdi"},
	},
	{
		ID:      "quran_husary",
		Name:    "Radio Al-Husary 24 Jam",
		Reciter: "Mahmoud Khalil Al-Husary",
		Style:   "Murattal 24 Jam",
		URL:     "https://backup.qurango.net/radio/mahmoud_khalil_alhussary",
		Source:  "MP3Quran.net",
		Aliases: []string{"husary", "hussary", "al husary", "khalil"},
	},
	{
		ID:      "quran_minshawi",
		Name:    "Radio Al-Minshawi 24 Jam",
		Reciter: "Mohammed Siddiq Al-Minshawi",
		Style:   "Murattal 24 Jam",
		URL:     "https://backup.qurango.net/radio/mohammed_siddiq_alminshawi",
		Source:  "MP3Quran.net",
		Aliases: []string{"minshawi", "minsyawi", "siddiq", "al minshawi"},
	},
	{
		ID:      "quran_tarateel",
		Name:    "Radio Tilawah Singkat 24 Jam",
		Reciter: "Berbagai Qari (Tarateel)",
		Style:   "Tilawah 24 Jam",
		URL:     "https://backup.qurango.net/radio/tarateel",
		Source:  "MP3Quran.net",
		Aliases: []string{"tarateel", "tilawah", "tilawah singkat", "pendek"},
	},
}

var quranQaris = []QariInfo{
	{
		ID:      "alafasy",
		Name:    "Mishary Rashid Alafasy",
		Style:   "Murattal",
		BaseURL: "https://download.quranicaudio.com/quran/mishaari_raashid_al_3afaasee/",
		Source:  "QuranicAudio",
	},
	{
		ID:      "abdulbasit",
		Name:    "Abdul Basit Abdus Samad",
		Style:   "Murattal",
		BaseURL: "https://download.quranicaudio.com/quran/abdul_basit_murattal/",
		Source:  "QuranicAudio",
	},
	{
		ID:      "sudais",
		Name:    "Abdurrahman As-Sudais",
		Style:   "Murattal",
		BaseURL: "https://download.quranicaudio.com/quran/abdurrahmaan_as-sudays/",
		Source:  "QuranicAudio",
	},
	{
		ID:      "muaiqly",
		Name:    "Maher Al-Muaiqly",
		Style:   "Murattal",
		BaseURL: "https://download.quranicaudio.com/quran/maher_almu3aiqly/year1440/",
		Source:  "QuranicAudio",
	},
	{
		ID:      "ghamdi",
		Name:    "Saad Al-Ghamdi",
		Style:   "Murattal",
		BaseURL: "https://download.quranicaudio.com/quran/sa3d_al-ghaamidi/complete/",
		Source:  "QuranicAudio",
	},
}

// quranSurahs is the complete 114-surah catalog with Indonesian pronunciation aliases.
var quranSurahs = []SurahInfo{
	{1, "Al-Fatihah", "الفاتحة", "Pembukaan", 7, "Makkiyah", []string{"fatihah", "fatiha", "al fatiha", "alfatihah", "ummul quran"}},
	{2, "Al-Baqarah", "البقرة", "Sapi Betina", 286, "Madaniyah", []string{"baqarah", "baqoroh", "al baqoroh", "albaqarah", "ayat kursi"}},
	{3, "Ali 'Imran", "آل عمران", "Keluarga Imran", 200, "Madaniyah", []string{"ali imran", "al imran", "imran", "aliimran"}},
	{4, "An-Nisa'", "النساء", "Wanita", 176, "Madaniyah", []string{"nisa", "annisa", "an nisa"}},
	{5, "Al-Ma'idah", "المائدة", "Hidangan", 120, "Madaniyah", []string{"maidah", "al maidah", "almaidah"}},
	{6, "Al-An'am", "الأنعام", "Binatang Ternak", 165, "Makkiyah", []string{"anam", "al anam", "alanam"}},
	{7, "Al-A'raf", "الأعراف", "Tempat Tertinggi", 206, "Makkiyah", []string{"araf", "al araf", "alaraf"}},
	{8, "Al-Anfal", "الأنفال", "Rampasan Perang", 75, "Madaniyah", []string{"anfal", "alanfal"}},
	{9, "At-Taubah", "التوبة", "Pengampunan", 129, "Madaniyah", []string{"taubah", "tobat", "attaubah", "at taubah", "tawbah"}},
	{10, "Yunus", "يونس", "Nabi Yunus", 109, "Makkiyah", []string{"yunus"}},
	{11, "Hud", "هود", "Nabi Hud", 123, "Makkiyah", []string{"hud"}},
	{12, "Yusuf", "يوسف", "Nabi Yusuf", 111, "Makkiyah", []string{"yusuf", "yusup"}},
	{13, "Ar-Ra'd", "الرعد", "Guruh", 43, "Madaniyah", []string{"rad", "ar rad", "arrad", "rodu"}},
	{14, "Ibrahim", "إبراهيم", "Nabi Ibrahim", 52, "Makkiyah", []string{"ibrahim"}},
	{15, "Al-Hijr", "الحجر", "Gunung Al-Hijr", 99, "Makkiyah", []string{"hijr", "alhijr"}},
	{16, "An-Nahl", "النحل", "Lebah", 128, "Makkiyah", []string{"nahl", "annahl"}},
	{17, "Al-Isra'", "الإسراء", "Perjalanan Malam", 111, "Makkiyah", []string{"isra", "alisra", "bani israil"}},
	{18, "Al-Kahfi", "الكهف", "Gua", 110, "Makkiyah", []string{"kahfi", "kahf", "al kahf", "alkahfi", "alkahf"}},
	{19, "Maryam", "مريم", "Maryam", 98, "Makkiyah", []string{"maryam", "mariam"}},
	{20, "Taha", "طه", "Taha", 135, "Makkiyah", []string{"taha", "thaha", "toha", "ta ha"}},
	{21, "Al-Anbiya'", "الأنبياء", "Para Nabi", 112, "Makkiyah", []string{"anbiya", "alanbiya"}},
	{22, "Al-Hajj", "الحج", "Haji", 78, "Madaniyah", []string{"hajj", "haji", "alhajj"}},
	{23, "Al-Mu'minun", "المؤمنون", "Orang-orang Mukmin", 118, "Makkiyah", []string{"muminun", "mukminun", "almuminun"}},
	{24, "An-Nur", "النور", "Cahaya", 64, "Madaniyah", []string{"nur", "annur"}},
	{25, "Al-Furqan", "الفرقان", "Pembeda", 77, "Makkiyah", []string{"furqan", "furqon", "alfurqan"}},
	{26, "Asy-Syu'ara'", "الشعراء", "Para Penyair", 227, "Makkiyah", []string{"syuara", "shuara", "asysyuara", "asy syuara"}},
	{27, "An-Naml", "النمل", "Semut", 93, "Makkiyah", []string{"naml", "annaml"}},
	{28, "Al-Qasas", "القصص", "Kisah-kisah", 88, "Makkiyah", []string{"qasas", "qashash", "qoshosh", "alqasas"}},
	{29, "Al-'Ankabut", "العنكبوت", "Laba-laba", 69, "Makkiyah", []string{"ankabut", "alankabut"}},
	{30, "Ar-Rum", "الروم", "Romawi", 60, "Makkiyah", []string{"rum", "arrum"}},
	{31, "Luqman", "لقمان", "Luqman", 34, "Makkiyah", []string{"luqman", "lukman"}},
	{32, "As-Sajdah", "السجدة", "Sajdah", 30, "Makkiyah", []string{"sajdah", "assajdah", "sajadah"}},
	{33, "Al-Ahzab", "الأحزاب", "Golongan yang Bersekutu", 73, "Madaniyah", []string{"ahzab", "alahzab"}},
	{34, "Saba'", "سبأ", "Kaum Saba'", 54, "Makkiyah", []string{"saba"}},
	{35, "Fatir", "فاطر", "Pencipta", 45, "Makkiyah", []string{"fatir", "fathir"}},
	{36, "Yasin", "يس", "Yasin", 83, "Makkiyah", []string{"yasin", "ya sin", "yaseen", "yaasin"}},
	{37, "As-Saffat", "الصافات", "Barisan-barisan", 182, "Makkiyah", []string{"saffat", "shaffat", "shoffat", "assaffat"}},
	{38, "Sad", "ص", "Sad", 88, "Makkiyah", []string{"sad", "shad", "shod"}},
	{39, "Az-Zumar", "الزمر", "Rombongan", 75, "Makkiyah", []string{"zumar", "azzumar"}},
	{40, "Ghafir", "غافر", "Yang Mengampuni", 85, "Makkiyah", []string{"ghafir", "gofir", "al mumin", "almukmin"}},
	{41, "Fussilat", "فصلت", "Yang Dijelaskan", 54, "Makkiyah", []string{"fussilat", "fushshilat", "fusilat"}},
	{42, "Asy-Syura", "الشورى", "Musyawarah", 53, "Makkiyah", []string{"syura", "shura", "asysyura"}},
	{43, "Az-Zukhruf", "الزخرف", "Perhiasan", 89, "Makkiyah", []string{"zukhruf", "zuhruf", "azzukhruf"}},
	{44, "Ad-Dukhan", "الدخان", "Kabut", 59, "Makkiyah", []string{"dukhan", "dukhon", "addukhan"}},
	{45, "Al-Jasiyah", "الجاثية", "Yang Berlutut", 37, "Makkiyah", []string{"jasiyah", "jatsiyah", "jathiyah", "aljasiyah"}},
	{46, "Al-Ahqaf", "الأحقاف", "Bukit-bukit Pasir", 35, "Makkiyah", []string{"ahqaf", "ahkaf", "alahqaf"}},
	{47, "Muhammad", "محمد", "Nabi Muhammad", 38, "Madaniyah", []string{"muhammad"}},
	{48, "Al-Fath", "الفتح", "Kemenangan", 29, "Madaniyah", []string{"fath", "alfath", "fatah"}},
	{49, "Al-Hujurat", "الحجرات", "Kamar-kamar", 18, "Madaniyah", []string{"hujurat", "hujurot", "alhujurat"}},
	{50, "Qaf", "ق", "Qaf", 45, "Makkiyah", []string{"qaf", "qof"}},
	{51, "Az-Zariyat", "الذاريات", "Angin yang Menerbangkan", 60, "Makkiyah", []string{"zariyat", "dzariyat", "dhariyat", "azzariyat"}},
	{52, "At-Tur", "الطور", "Bukit Tur", 49, "Makkiyah", []string{"tur", "thur", "attur"}},
	{53, "An-Najm", "النجم", "Bintang", 62, "Makkiyah", []string{"najm", "najam", "annajm"}},
	{54, "Al-Qamar", "القمر", "Bulan", 55, "Makkiyah", []string{"qamar", "qomar", "alqamar"}},
	{55, "Ar-Rahman", "الرحمن", "Yang Maha Pemurah", 78, "Madaniyah", []string{"rahman", "rohman", "arrahman", "ar rahman"}},
	{56, "Al-Waqi'ah", "الواقعة", "Hari Kiamat", 96, "Makkiyah", []string{"waqiah", "wakiah", "waqi'ah", "alwaqiah", "al waqiah"}},
	{57, "Al-Hadid", "الحديد", "Besi", 29, "Madaniyah", []string{"hadid", "alhadid"}},
	{58, "Al-Mujadalah", "المجادلة", "Gugatan", 22, "Madaniyah", []string{"mujadalah", "mujadilah", "almujadalah"}},
	{59, "Al-Hasyr", "الحشر", "Pengusiran", 24, "Madaniyah", []string{"hasyr", "hashr", "hasyar", "alhasyr"}},
	{60, "Al-Mumtahanah", "الممتحنة", "Wanita yang Diuji", 13, "Madaniyah", []string{"mumtahanah", "almumtahanah"}},
	{61, "As-Saff", "الصف", "Barisan", 14, "Madaniyah", []string{"saff", "shaff", "shof", "assaff"}},
	{62, "Al-Jumu'ah", "الجمعة", "Jumat", 11, "Madaniyah", []string{"jumuah", "jumat", "aljumuah"}},
	{63, "Al-Munafiqun", "المنافقون", "Orang-orang Munafik", 11, "Madaniyah", []string{"munafiqun", "munafikun", "almunafiqun"}},
	{64, "At-Tagabun", "التغابن", "Pengungkapan Kesalahan", 18, "Madaniyah", []string{"tagabun", "taghabun", "attagabun"}},
	{65, "At-Talaq", "الطلاق", "Talak", 12, "Madaniyah", []string{"talaq", "thalaq", "talak", "attalaq"}},
	{66, "At-Tahrim", "التحريم", "Pengharaman", 12, "Madaniyah", []string{"tahrim", "attahrim"}},
	{67, "Al-Mulk", "الملك", "Kerajaan", 30, "Makkiyah", []string{"mulk", "almulk", "al mulk", "tabarak"}},
	{68, "Al-Qalam", "القلم", "Pena", 52, "Makkiyah", []string{"qalam", "qolam", "alqalam"}},
	{69, "Al-Haqqah", "الحاقة", "Hari Kiamat", 52, "Makkiyah", []string{"haqqah", "haqqoh", "alhaqqah"}},
	{70, "Al-Ma'arij", "المعارج", "Tempat Naik", 44, "Makkiyah", []string{"maarij", "almaarij"}},
	{71, "Nuh", "نوح", "Nabi Nuh", 28, "Makkiyah", []string{"nuh"}},
	{72, "Al-Jinn", "الجن", "Jin", 28, "Makkiyah", []string{"jinn", "jin", "aljinn", "aljin"}},
	{73, "Al-Muzzammil", "المزمل", "Orang yang Berselimut", 20, "Makkiyah", []string{"muzzammil", "muzammil", "muzamil", "almuzzammil"}},
	{74, "Al-Muddassir", "المدثر", "Orang yang Berkemul", 56, "Makkiyah", []string{"muddassir", "muddatstsir", "mudasir", "almuddassir"}},
	{75, "Al-Qiyamah", "القيامة", "Hari Kiamat", 40, "Makkiyah", []string{"qiyamah", "kiamat", "alqiyamah"}},
	{76, "Al-Insan", "الإنسان", "Manusia", 31, "Madaniyah", []string{"insan", "alinsan", "ad dahr"}},
	{77, "Al-Mursalat", "المرسلات", "Malaikat yang Diutus", 50, "Makkiyah", []string{"mursalat", "almursalat"}},
	{78, "An-Naba'", "النبأ", "Berita Besar", 40, "Makkiyah", []string{"naba", "annaba", "juz amma", "amma"}},
	{79, "An-Nazi'at", "النازعات", "Malaikat Pencabut", 46, "Makkiyah", []string{"naziat", "annaziat"}},
	{80, "'Abasa", "عبس", "Ia Bermuka Masam", 42, "Makkiyah", []string{"abasa"}},
	{81, "At-Takwir", "التكوير", "Menggulung", 29, "Makkiyah", []string{"takwir", "attakwir"}},
	{82, "Al-Infitar", "الإنفطار", "Terbelah", 19, "Makkiyah", []string{"infitar", "infithar", "alinfitar"}},
	{83, "Al-Mutaffifin", "المطففين", "Orang-orang yang Curang", 36, "Makkiyah", []string{"mutaffifin", "muthaffifin", "mutafifin", "almutaffifin"}},
	{84, "Al-Insyiqaq", "الإنشقاق", "Terbelah", 25, "Makkiyah", []string{"insyiqaq", "inshiqaq", "insikak", "alinsyiqaq"}},
	{85, "Al-Buruj", "البروج", "Gugusan Bintang", 22, "Makkiyah", []string{"buruj", "alburuj"}},
	{86, "At-Tariq", "الطارق", "Yang Datang di Malam Hari", 17, "Makkiyah", []string{"tariq", "thariq", "thoriq", "attariq"}},
	{87, "Al-A'la", "الأعلى", "Yang Paling Tinggi", 19, "Makkiyah", []string{"ala", "al ala", "alala"}},
	{88, "Al-Gasyiyah", "الغاشية", "Hari Pembalasan", 26, "Makkiyah", []string{"gasyiyah", "ghasyiyah", "ghashiyah", "algasyiyah"}},
	{89, "Al-Fajr", "الفجر", "Fajar", 30, "Makkiyah", []string{"fajr", "fajar", "alfajr"}},
	{90, "Al-Balad", "البلد", "Negeri", 20, "Makkiyah", []string{"balad", "albalad"}},
	{91, "Asy-Syams", "الشمس", "Matahari", 15, "Makkiyah", []string{"syams", "shams", "asysyams"}},
	{92, "Al-Lail", "الليل", "Malam", 21, "Makkiyah", []string{"lail", "layl", "allail"}},
	{93, "Ad-Duha", "الضحى", "Waktu Dhuha", 11, "Makkiyah", []string{"duha", "dhuha", "adduha", "adh dhuha"}},
	{94, "Al-Insyirah", "الشرح", "Kelapangan", 8, "Makkiyah", []string{"insyirah", "asy syarh", "syarh", "alam nasyrah", "alinsyirah"}},
	{95, "At-Tin", "التين", "Buah Tin", 8, "Makkiyah", []string{"tin", "attin"}},
	{96, "Al-'Alaq", "العلق", "Segumpal Darah", 19, "Makkiyah", []string{"alaq", "alak", "alalaq", "iqra"}},
	{97, "Al-Qadr", "القدر", "Kemuliaan", 5, "Makkiyah", []string{"qadr", "qadar", "alqadr"}},
	{98, "Al-Bayyinah", "البينة", "Bukti Nyata", 8, "Madaniyah", []string{"bayyinah", "bayinah", "albayyinah"}},
	{99, "Az-Zalzalah", "الزلزلة", "Kegoncangan", 8, "Madaniyah", []string{"zalzalah", "zilzal", "azzalzalah"}},
	{100, "Al-'Adiyat", "العاديات", "Kuda Perang yang Berlari Kencang", 11, "Makkiyah", []string{"adiyat", "aladiyat"}},
	{101, "Al-Qari'ah", "القارعة", "Hari Kiamat", 11, "Makkiyah", []string{"qariah", "qoriah", "alqariah"}},
	{102, "At-Takasur", "التكاثر", "Bermegah-megahan", 8, "Makkiyah", []string{"takasur", "takatsur", "attakasur"}},
	{103, "Al-'Asr", "العصر", "Masa", 3, "Makkiyah", []string{"asr", "ashr", "ashar", "alasr"}},
	{104, "Al-Humazah", "الهمزة", "Pengumpat", 9, "Makkiyah", []string{"humazah", "alhumazah"}},
	{105, "Al-Fil", "الفيل", "Gajah", 5, "Makkiyah", []string{"fil", "fiil", "alfil"}},
	{106, "Quraisy", "قريش", "Suku Quraisy", 4, "Makkiyah", []string{"quraisy", "quraish", "qurays"}},
	{107, "Al-Ma'un", "الماعون", "Barang-barang yang Berguna", 7, "Makkiyah", []string{"maun", "almaun"}},
	{108, "Al-Kausar", "الكوثر", "Nikmat yang Banyak", 3, "Makkiyah", []string{"kausar", "kautsar", "kawthar", "alkausar"}},
	{109, "Al-Kafirun", "الكافرون", "Orang-orang Kafir", 6, "Makkiyah", []string{"kafirun", "alkafirun"}},
	{110, "An-Nasr", "النصر", "Pertolongan", 3, "Madaniyah", []string{"nasr", "nashr", "annasr"}},
	{111, "Al-Lahab", "المسد", "Gejolak Api", 5, "Makkiyah", []string{"lahab", "masad", "al masad", "allahab"}},
	{112, "Al-Ikhlas", "الإخلاص", "Ikhlas", 4, "Makkiyah", []string{"ikhlas", "ihlas", "alikhlas", "al ikhlas", "qulhu"}},
	{113, "Al-Falaq", "الفلق", "Waktu Subuh", 5, "Makkiyah", []string{"falaq", "falak", "alfalaq"}},
	{114, "An-Nas", "الناس", "Manusia", 6, "Makkiyah", []string{"nas", "naas", "annas", "an nas"}},
}
