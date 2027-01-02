# bgm: Budget Manager

Türkçe | [English](bgm.md)

bgm Azure abonelikleriniz hakkında iki soruyu cevaplar: içlerinde ne var ve ne kadara mal oluyor? Yüzlerce
kaynağın listesi yerine her tür için tek satır görürsünüz (AKS, PostgreSQL, PVC, Redis, virtual network…):
kaç adet olduğu ve son bir, üç ya da altı aydaki maliyeti. Satıra tıklayınca arkasındaki kaynaklar açılır.

![bgm'in ilk sayfası: her kaynak türü bir satır, yanında adedi ve maliyeti](images/bgm_TR.png)

bgm yalnızca okur. Azure'da ve cluster'larınızda hiçbir şeyi değiştirmez, ikisine de bir şey kurulmaz.

Neye ne kadar harcandığını ve neyin değiştiğini tek sayfada anlatan bir [rapor](#rapor) da verir; PDF ya da Excel
olarak kaydedilir. [Öneriler](#öneriler) ise daha az ödemek için ne yapılabileceğini, ne kadar tasarruf sağlayacağını ve
nedenini gösterir. bgm maliyet tahmini yapmaz.

Rehber, Türkçe arayüzdeki adları kullanır. Arayüz İngilizce açılır; dili **Shared settings** sayfasındaki **Language**
bölümünden, araç tek başına çalışıyorsa kendi üst çubuğundan değiştirebilirsiniz.

## Başlamadan önce

bgm `palamar`'ın içindedir ([README](../README_TR.md)) ve http://127.0.0.1:8760/bgm/ adresinde çalışır.
`palamar.yaml` dosyanızda `tools:` listesi varsa bgm'yi **Ortak ayarlar** sayfasındaki **Araçlar**
bölümünden açın. Tek başına çalıştırmak için (port 8768) Go 1.26 veya daha yenisiyle derleyin:
`go install github.com/ruchany13/kube-palamar/cmd/bgm@latest`.

Azure CLI, `az login` ve abonelikte iki rol gerekir:

| Rol | Ne için |
|---|---|
| Reader | kaynaklar, cluster'ların ve PostgreSQL sunucularının kullanımı |
| Cost Management Reader | maliyetler. Yoksa kaynaklar listelenir ama tutarları görünmez |
| Reservations Reader (isteğe bağlı, tenant'ta) | [rezervasyonların](#rezervasyonlar) bitiş tarihi ve kullanımı |

bgm, giriş yaptığınız tenant'ın aboneliklerini gösterir. Başka bir tenant için
`az login --tenant <tenant>` çalıştırın.

`kubectl` isteğe bağlıdır. AKS'nin oluşturduğu diskler PVC adını bir etikette taşır, bgm bunu okur.
`palamar.yaml`'daki kube context'leri için ayrıca `kubectl get pv` çalıştırır; böylece elle bağlanmış
diskleri ve PVC'si silinmiş volume'ları (`Released`) da bulur.

## İlk sayfa

Dönemi ve abonelikleri seçin. Menüdeki **Tüm abonelikler** onları birlikte gösterir; bir ya da birkaçını görmek için
işaretleyip **Göster**'e basın. Birlikte görünümde
sayfa seçilenleri toplar, en üstte her birinin maliyetini verir ve her kaynağın altına hangi abonelikte olduğunu
yazar. Maliyetini okuyamadığınız ya da başka para biriminde faturalanan abonelik toplama girmez, sayfa bunu
belirtir.

Önce kaynaklar gelir, maliyetler ay ay eklenir. İlk seferinde bu abonelik başına birkaç dakika sürebilir, çünkü
Azure maliyetlerin ne sıklıkta okunabileceğini sınırlar. Sonraki açılışlar hızlıdır.

- **Geçen ay** biten son aydır; **Değişim** onu bir önceki ayla karşılaştırır.
- **Bu ay (şu ana kadar)** bitmemiş aydır ve dönem toplamına hiçbir zaman katılmaz.
- **6 aylık ortalama** (ya da 3 aylık), dönem toplamının ay sayısına bölümüdür. Dönemden yeni bir kaynak, var olmadığı
  aylarda sıfır sayılır; bu yüzden ortalaması bugünkü aylık maliyetinden düşük çıkar.
- **Pay**, türün dönem toplamındaki payıdır.
- Virtual network gibi ücretsiz kaynaklar gösterilmez. Görmek için **Ücretsizleri gizle** seçeneğini kaldırın; ücretsiz
  türler o zaman **Maliyeti olmayanlar** satırında toplanır. Arama ücretsiz olanları da bulur.
- bgm'nin adını bilmediği türler Azure'daki tür adıyla gösterilir, hiçbir şey dışarıda kalmaz.

Her tutar tam olarak bir satırdadır, yani satırların toplamı genel toplamı verir. Üç satırın
açıklaması:

- **AKS**, cluster'ın node resource group'undaki her şeyi (node'lar, load balancer'lar, public IP'ler) ve
  cluster'ın kendi ücretini kapsar. Parçaları görmek için cluster'a tıklayın.
- **PVC (disk)**, PersistentVolumeClaim disklerini kapsar; bunlar AKS'de ayrıca sayılmaz. Azure Files
  kullanan PVC'ler listelenmez: Azure onları storage account başına ücretlendirir, bu yüzden **Storage
  account** satırındadırlar.
- **Bir kaynağa bağlı değil**, Azure'un kaynak belirtmediği ücretlerdir (ör. marketplace).

### Artık Azure'da olmayanlar

Silinmiş kaynaklar için önceki aylarda ücret ödenmiştir. Bu yüzden toplamlara dahildirler ve rakamlar faturayla tutar,
ama ilk bakışta görünmezler: her listenin sonunda **Artık Azure'da olmayanlar** adlı kapalı bir satırdadırlar. Satıra
tıklayınca tek tek açılırlar, en son silinen en üsttedir. Yanlarında şunlardan biri yazar:

- **silindi: 6 Kas 2026**: Azure günü hâlâ biliyorsa. Azure silme kayıtlarını 90 gün saklar; bgm bulduğu günleri bu
  bilgisayarda tutar, böylece sonradan kaybolmazlar.
- **son ücret: Eki 2026**: gün bilinmiyorsa. Kaynak, son ücretinden sonra bir süre daha durmuş olabilir. Bu durumda
  **silinmiş** kesin demektir, çünkü Azure her diski listeler. **Büyük olasılıkla silinmiş** ise Azure'un o türdeki
  bazı kaynakları listelemeyebileceğini anlatır.

## Detaylar

Bir türe tıklayınca kaynakları açılır. Her adın altında ne olduğu yazar: PVC'de namespace, cluster ve boyut,
PostgreSQL'de sürüm ve boyut. Küçük sütunlar aylarını gösterir, sonuncusu bitmemiş aydır; tutarlar için fareyi
üzerinde tutun. Sarı etiket bakılması gereken bir durumdur. Örneğin **Unattached** diski hiçbir node kullanmıyordur
ama ücreti işler. Gri etiket kaynağın silindiğini gösterir. Küçük ekranda listelerde küçük sütunlar, pay ve
ortalama görünmez; telefonda değişim de görünmez.

Bir kaynağa tıklayınca kendi sayfası açılır: her ayın maliyeti, özellikleri ve cluster ise maliyetinin
türlerine göre nelerden oluştuğu. Parçaları tek tek görmek için türüne tıklayın. Geri dönmek için **Esc**, üstteki düğme ya da tarayıcının
geri düğmesi kullanılır.

Cluster sayfasında **node pool**'lar görünür: şu anki node sayısı ve autoscaler sınırları, son 30 günde node sayısının
nasıl değiştiği, CPU ve bellek, node diskleriyle birlikte pool'un maliyeti. Ortalama ilk node'la
başlar, böylece yeni açılmış bir pool olduğundan küçük görünmez.

Pool'a tıklayınca makineleri (Azure onları bir scale set içinde tutar) ve node diskleri görünür. Sürüm yükseltmeleri ve
autoscaler scale set'i değiştirmez. Pool silinip yeniden oluşturulduysa öncekiler, kendi diskleriyle birlikte **Eski
scale set'ler** satırındadır.
**Node diskleri** satırındaki sayı şu an var olan diskleri değil, okunan aylarda ücreti yazılan bütün diskleri sayar: her
yeni node kendi OS diskiyle gelir, autoscaler ve sürüm yükseltmeleri de node'ları yeniler.
Makinelerin maliyetine, onları karşılayan [rezervasyonlardan](#rezervasyonlar) düşen pay dahildir.

PostgreSQL flexible server'larda son 30 günün CPU, bellek,
disk ve bağlantı değerleri de görünür: ortalama (çubuk) ve herhangi bir saatteki en yüksek değer (çizgi).

## Rezervasyonlar

Rezervasyon, bir makine ya da veritabanı türünü bir ya da üç yıl kullanacağınıza dair Azure'a verdiğiniz sözdür;
karşılığında daha düşük fiyat ödersiniz. Ücreti kullansanız da kullanmasanız da her ay alınır, karşıladığı kaynaklar ise
sıfır tutar. Bu yüzden portalda cluster ucuz, rezervasyon pahalı görünür.

bgm ücreti kullanıldığı yere yazar. Azure, her kaynağın bir rezervasyonu kaç saat kullandığını faturada bildirir; bgm
aylık ücreti bu saatlere böler. Böylece cluster, node pool ya da veritabanı gerçek maliyetiyle görünür, yanında bunun ne
kadarının rezervasyondan geldiği yazar. Hiçbir kaynağın kullanmadığı kısım **Kullanılmayan rezervasyon** satırında kalır:
bu, boşa ödenen paradır.

- Hiçbir tutar eklenmez ya da kaybolmaz. Genel toplam da aboneliklerin toplamları da faturadakiyle aynıdır.
- Bir VM boyutunun rezervasyonu önce kendi boyutunu, sonra aynı serinin diğer boyutlarını çekirdek sayısına göre karşılar.
- Ücreti bir abonelik öderken başka bir abonelik kullanıyor olabilir. Kullanıldığı yerde görmek için ikisini birlikte
  açın. Tek abonelikte, diğerlerinin kullandığı kısım kullanılmamış sayılır.
- Bütün yılların ücreti peşin ödenmişse bölünmez, çünkü o ücret tek bir aya ait değildir. Henüz tek aylık ödemesi olan
  rezervasyon da bölünmez.
- Bitmemiş ayda kullanılmayan kısım bir iki günlük fazla görünür, çünkü Azure kullanımı gecikmeli bildirir.

Azure rezervasyonları kaynak olarak listelemez; bgm maliyetlerde bulduğu siparişleri gösterir. Neyi kapsadıkları ve
süreleri faturadan gelir, ek rol gerektirmez.

Adet, bitiş tarihi, yenileme ve son 7 ile 30 günde ne kadarının kullanıldığı için tenant'ta **Reservations Reader**
rolü ya da rezervasyon siparişinde Reader gerekir. Bu rolü orada Reservations Administrator veya User Access
Administrator olan biri verebilir. Rol yoksa **Kullanılmayan rezervasyon** sayfası neyin eksik olduğunu yazar, kalan her şey çalışır.

## Rapor

Üstteki **Rapor** düğmesi, seçili abonelikler ve dönem için raporu açar. Raporda yalnızca olan ve olmuş olan yer alır:

- **Ne oldu?** son ayın bir önceki ayla farkı, dönem toplamı, en pahalı ve en ucuz ay, en büyük maliyetler, en
  büyük artış ve düşüş; cümlelerle ve grafikle
- **Abonelikler**: birden çok abonelik varsa her birinin maliyeti
- **Ne değişti?** maliyeti en çok değişen kaynaklar, hem önceki aya hem dönemin başına göre; yeni gelenler ve
  gidenler işaretlidir
- **Bakılması gerekenler**: hiçbir node'un kullanmadığı diskler, durdurulmuş ama ücreti işleyen cluster ve sunucular, 90 gün
  içinde biten ya da %80'den az kullanılan rezervasyonlar
- Ay ay **Türlere göre maliyet** ve **Kaynaklar**: maliyeti olanlar ve listeye alınmayan ücretsizlerin sayısı
- Node pool'larıyla **Cluster'lar**, kullanımlarıyla **Veritabanları**
- **Eksik olanlar**: okunamayan ne varsa; böylece boşluk sıfır sanılmaz

İki düğme raporu kaydeder. Maliyetler okunurken ikisi de kapalıdır.

- **PDF** tarayıcının yazdırma penceresini açar; orada **PDF olarak kaydet**'i seçin.
- **Excel** aynı rakamları ve cümleleri, arkalarındaki her şeyle birlikte `.xlsx` dosyası olarak kaydeder: özet,
  değişenler, bulgular, özellikleriyle her kaynak (ücretsiz olanlar ve silinmiş her disk dahil), cluster parçaları,
  node pool'lar ve veritabanları ayrı sayfalardadır. Toplamlar Excel'deki filtrelere uyar. Okunamayan ay sıfır değil
  boştur. Grafikler yalnızca PDF'tedir.

Diğer sayfaları tarayıcının menüsünden yazdırabilirsiniz; listelerde her ay ve özellik ayrı sütun olur.

Dosyalarda kaynaklarınızın adları, ID'leri ve maliyetleri bulunur; kime gönderdiğinize dikkat edin.

## Öneriler

Üstteki **Öneriler** düğmesi, seçili aboneliklerde daha az ödemek için neler yapılabileceğini listeler. bgm bunların
hiçbirini sizin yerinize yapmaz, yalnızca okur.

![Öneriler: aylık olası tasarruf ve her öneri için bir kart](images/bgm-advice_TR.png)

İlk sayı **aylık olası tasarruftur**. Altında her öneri için bir kart vardır, en çok tasarruf sağlayan en üsttedir. Karta
tıklayınca nedenini, son ayda neyin değiştiğini, ölçümleri, adım adım hesabı ve uygulamadan önce neyi kontrol etmeniz
gerektiğini görürsünüz. Adlar kaynağın kendi sayfasını açar.

| bgm neye bakar | Tasarruf |
|---|---|
| Hiçbir node'un kullanmadığı diskler, hiçbir şeyin kullanmadığı public IP'ler, durdurulmuş ama ücreti devam eden cluster ve sunucular | geçen ayki maliyetleri |
| Ücreti ödenen ama boşta duran bir rezervasyon varken aynı bölgede başka boyutta bir node pool'un tam fiyat ödemesi | taşınabilecek node'ların tam fiyatı |
| En yoğun anında bile az kullanılan node pool'lar | daha az node ya da yarı boyutta node |
| En yoğun anında bile az kullanılan PostgreSQL sunucuları | yarı boyut |
| Adı test sunucusuna benzeyen bir sunucuda yüksek erişilebilirlik | ikinci sunucu |
| Aylar boyunca değişmeyen, tam fiyatlı kullanım | bir yıllık rezervasyonla aradaki fark; kartta yanında üç yıllık da yazar |
| Maliyeti giderek artan Log Analytics, storage ve diskler; büyük kısmı boş duran PostgreSQL depolaması | yok, yalnızca bilgi |

**Ne kadar emin olunduğu** her kartta yazar:

- **kesin**: ücreti ödeniyor ama kullanılmıyor
- **muhtemel**: 30 günlük kullanımdan ve liste fiyatlarından çıkıyor
- **sorulmalı**: veriler yetmez, kaynağı bilen birine sormak gerekir
- **bilgi**: tasarruf tutarı verilmez

**Hiçbir tasarruf iki kez sayılmaz.** bgm kurallara sizin izleyeceğiniz sırayla bakar: önce kullanılmayanlar silinir,
sonra boştaki rezervasyonlar doldurulur, sonra büyük olanlar küçültülür, en son kalan kısım rezerve edilir. İki öneri aynı
parayı kazandırıyorsa ikisi de gösterilir, ama birinde **toplama dahil değil** yazar. Yalnızca tam fiyat ödeyen node ve
sunucular tasarruf sağlar; rezervasyonun karşıladığı kısmın ücreti her durumda ödenir.

**bgm bilmediğini söyler.** Fiyatı ya da ölçümü olmayan tutarın yerinde **—** ve nedeni yazar. 30 günden az verisi olan bir
kaynak için boyut önerisi verilmez. Her değişiklikte pay bırakılır: değişiklikten sonra en yoğun node'da CPU en çok %70,
bellek en çok %75 olabilir. Sayfanın sonundaki **Kapsam dışında kalanlar**, bakılan ama öneri verilmeyen kaynakları
sayar.

Karttaki **Bize uygun değil** düğmesi öneriyi gizler. Öneri toplamdan çıkar, diğerleri de onsuz yeniden hesaplanır. Bunu
yalnızca tarayıcınız hatırlar. Gizlenenler sayfanın sonundadır; **Yeniden göster** ile geri gelirler.

[Raporun](#rapor) Excel dosyasında öneriler ayrı bir sayfadadır; gizlenenler oradaki toplama da girmez.

Uygulamadan önce bilmeniz gerekenler:

- Fiyatlar Azure'un herkese açık liste fiyatlarıdır. Sözleşmenizde indirim varsa gerçek tasarruf daha azdır.
- Kullanım, pod'ların istediği değil gerçekten kullandığı miktardır. Node'ları request'ler tutuyorsa önce onları düşürün;
  kart bunu belirtir.
- Spot ve Windows node'lar kapsam dışındadır. Yeni rezervasyon yalnızca node pool'lar ve PostgreSQL için hesaplanır, diğer
  sanal makineler ve Redis için hesaplanmaz.
- Bir rezervasyonun hangi abonelikte geçerli olduğu scope'una bağlıdır. Kullanıcınız scope'u okuyamıyorsa kart bunun
  kontrol edilmesi gerektiğini yazar.

## Rakamlar doğru mu?

bgm, vergiler hariç *gerçek maliyeti* (actual cost) fatura para biriminde gösterir. Karşılaştırmak için Azure
portalında aynı abonelik ve ay için **Cost analysis**'i açıp **Actual cost**'u seçin. Toplamlar aynıdır. Tek bir
kaynak, [rezervasyonlardan](#rezervasyonlar) düşen payı kadar bgm'de daha pahalı görünebilir; sayfasında bu pay yazar. Azure ücretleri gecikmeli ekler; içinde bulunulan ay ve biten ayın ilk günleri bu
yüzden değişebilir.

## Ne saklanır

Maliyetler `~/.local/state/bgm/costs` (ya da `$XDG_STATE_HOME/bgm/costs`) altında, yalnızca sizin okuyabileceğiniz
şekilde tutulur: kaynakların ID'leri ve aylık tutarları. Biten bir ay, sonraki ayın beşinci gününden sonra son bir
kez okunur, bir daha okunmaz. Kaynakların silindiği günler ve kullandıkları
rezervasyon saatleri de burada tutulur. Diğer aylar günde en fazla bir kez ya da **Yenile**'ye basınca okunur, ama 15 dakikadan
sık okunmaz. Baştan başlamak için klasörü silin.

Öneriler için bgm, Azure'un herkese açık fiyat listesine (`https://prices.azure.com`) sorar; bunun için giriş gerekmez.
Yalnızca bölge, servis, boyut ve para birimi gönderilir; ad, ID ya da abonelik gönderilmez. Fiyatlar 7 gün boyunca
`costs`'un yanındaki `prices` klasöründe saklanır.

## Bir şey eksikse

- **Maliyet yok … Cost Management Reader**: abonelikte bu rolü isteyin. Enterprise Agreement'ta bir yöneticinin
  abonelik sahiplerinin ücretleri görmesine izin vermesi de gerekebilir.
- **Azure, maliyetlerin ne sıklıkta okunabileceğini … sınırlar**: sınır tenant'taki herkesle paylaşılır. Okunan aylar saklanır;
  kalanlar için daha sonra **Yenile**'ye basın.
- **… fiyatı okunamadı**: bu bilgisayar `prices.azure.com` adresine ulaşamıyor ya da listede böyle bir boyut yok. Bu fiyata
  ihtiyaç duyan öneriler tutarsız gösterilir.
- **… cluster'ı okunamadı**: PVC adları disk etiketlerinden gelir. Diğer her şey çalışır.
