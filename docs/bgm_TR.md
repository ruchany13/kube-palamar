# bgm: Budget Manager

Türkçe | [English](bgm.md)

bgm bir Azure aboneliği hakkında iki soruyu cevaplar: içinde ne var ve ne kadara mal oluyor? Yüzlerce
kaynağın listesi yerine her tür için tek satır görürsünüz (AKS, PostgreSQL, PVC, Redis, virtual network…):
kaç adet olduğu ve son bir, üç ya da altı aydaki maliyeti. Satıra tıklayınca arkasındaki kaynaklar açılır.

bgm yalnızca okur. Azure'da ve cluster'larınızda hiçbir şeyi değiştirmez, ikisine de bir şey kurulmaz.

Bu ilk sürümdür. Neyin büyük ya da boşta olduğuna dair öneriler henüz yok.

## Başlamadan önce

bgm `palamar`'ın içindedir ([README](../README_TR.md)) ve http://127.0.0.1:8760/bgm/ adresinde çalışır.
`palamar.yaml` dosyanızda `tools:` listesi varsa bgm'yi **⚙ Shared settings** sayfasındaki **Tools**
bölümünden açın. Tek başına çalıştırmak için (port 8768) Go 1.26 veya daha yenisiyle derleyin:
`go install github.com/ruchany13/kube-palamar/cmd/bgm@latest`.

Azure CLI, `az login` ve abonelikte iki rol gerekir:

| Rol | Ne için |
|---|---|
| Reader | kaynaklar ve PostgreSQL sunucularının kullanımı |
| Cost Management Reader | maliyetler. Yoksa kaynaklar tutarsız listelenir |

bgm, giriş yaptığınız tenant'ın aboneliklerini gösterir. Başka bir tenant için
`az login --tenant <tenant>` çalıştırın.

`kubectl` isteğe bağlıdır. AKS'nin oluşturduğu diskler PVC adını bir etikette taşır, bgm bunu okur.
`palamar.yaml`'daki kube context'leri için ayrıca `kubectl get pv` çalıştırır; böylece elle bağlanmış
diskleri ve PVC'si silinmiş volume'ları (`Released`) da bulur.

## İlk sayfa

Bir abonelik ve dönem seçin. Önce kaynaklar gelir, maliyetler ay ay eklenir. İlk seferinde bu birkaç dakika
sürebilir, çünkü Azure maliyetlerin ne sıklıkta okunabileceğini sınırlar. Sonraki açılışlar hızlıdır.

- **Last month** biten son aydır; **Trend** onu bir önceki ayla karşılaştırır.
- **This month so far** bitmemiş aydır ve dönem toplamına hiçbir zaman katılmaz.
- **Only with a cost**, virtual network gibi ücretsiz türleri gizler.
- bgm'nin adını bilmediği türler Azure'daki tür adıyla gösterilir, hiçbir şey dışarıda kalmaz.

Her tutar tam olarak bir satırdadır, yani satırların toplamı aboneliğin toplamını verir. Üç satırın
açıklaması:

- **AKS**, cluster'ın node resource group'undaki her şeyi (node'lar, load balancer'lar, public IP'ler) ve
  cluster'ın kendi ücretini kapsar. Parçaları görmek için cluster'a tıklayın.
- **PVC (disk)**, PersistentVolumeClaim disklerini kapsar; bunlar AKS'de ayrıca sayılmaz. Azure Files
  kullanan PVC'ler listelenmez: Azure onları storage account başına ücretlendirir, bu yüzden **Storage
  account** satırındadırlar.
- **Not tied to a resource**, Azure'un kaynak belirtmediği ücretlerdir (ör. marketplace).

**not listed**, ücreti olan ama Azure'un listelemediği kaynağı gösterir: sonradan silinmiştir ya da Defender
for Cloud gibi bir plandır.

## Detaylar

Bir türe tıklayınca kaynakları aylara göre, bir kaynağa tıklayınca özellikleri açılır. PostgreSQL flexible
server'larda son 30 günün CPU, bellek, disk ve bağlantı değerleri de görünür: ortalama ve herhangi bir
saatteki en yüksek değer.

## Rakamlar doğru mu?

bgm, vergiler hariç *gerçek maliyeti* (actual cost) fatura para biriminde gösterir. Karşılaştırmak için Azure
portalında aynı abonelik ve ay için **Cost analysis**'i açıp **Actual cost**'u seçin. Rezervasyonlar satın
alındıkları aya yazılır. Azure ücretleri gecikmeli ekler; içinde bulunulan ay ve biten ayın ilk günleri bu
yüzden değişebilir.

## Ne saklanır

Maliyetler `~/.local/state/bgm/costs` (ya da `$XDG_STATE_HOME/bgm/costs`) altında, yalnızca sizin okuyabileceğiniz
şekilde tutulur: kaynakların ID'leri ve aylık tutarları. Biten bir ay, sonraki ayın beşinci gününden sonra son bir
kez okunur, bir daha okunmaz. Diğer aylar günde en fazla bir kez ya da **↻ Refresh**'e basınca okunur, ama 15 dakikadan
sık okunmaz. Baştan başlamak için klasörü silin.

## Bir şey eksikse

- **No costs … Cost Management Reader**: abonelikte bu rolü isteyin. Enterprise Agreement'ta bir yöneticinin
  abonelik sahiplerinin ücretleri görmesine izin vermesi de gerekebilir.
- **Azure limits how often costs can be read**: sınır tenant'taki herkesle paylaşılır. Okunan aylar saklanır;
  kalanlar için daha sonra **↻ Refresh**'e basın.
- **Cluster … could not be read**: PVC adları disk etiketlerinden gelir. Diğer her şey çalışır.
