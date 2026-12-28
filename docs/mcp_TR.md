# MCP: yapay zekâ asistanına release'lerinizi sormak

Türkçe | [English](mcp.md)

`palamar mcp`, bilgisayarınızdaki bir yapay zekâ asistanının (Claude Code, Claude Desktop veya başka bir MCP
istemcisi) çalışan palamar'a "prod'da neler drift'te?" ya da "stage'de olup prod'da olmayan secret'lar hangileri?"
gibi sorular sormasını sağlar. Salt okunurdur: apply, düzenleme ve secret değerleri web sayfasında, sizde kalır.

## Bağlama

palamar çalışıyor olmalı (`palamar start` veya servis). Ardından Claude Code için:

```bash
claude mcp add palamar -- palamar mcp
```

Claude Desktop için `claude_desktop_config.json` dosyasına şunu ekleyin. Masaüstü uygulamaları kabuğunuzdaki
`PATH`'i görmez; `which palamar` komutunun yazdığı tam yolu kullanın:

```json
{
  "mcpServers": {
    "palamar": { "command": "/usr/local/bin/palamar", "args": ["mcp"] }
  }
}
```

Komutu asistan kendisi başlatır ve onunla stdin/stdout üzerinden konuşur; port açılmaz. `palamar mcp` portu diğer
komutlar gibi bulur. palamar'ı `--port` ile başlatıyorsanız aynısını burada da verin.

## Araçlar

| Araç | Ne yapar |
|---|---|
| `hfm_status` | Ortam bazında release'ler: istenen ve kurulu chart sürümü, son diff'in sonucu |
| `hfm_scan` | Cluster'ları yeniden okur ve etkin bütün release'lere arka planda diff alır |
| `hfm_diff`, `hfm_diff_result` | Seçilen release'lere diff alır, değişecek kaynakları listeler |
| `hfm_diff_text` | Değişen satırlar; yalnızca `--diff-text` ile |
| `hfm_versions` | Daha yeni chart sürümü olan release'ler |
| `kvm_apps` | Ayarlardaki uygulamalar ve vault'ları |
| `kvm_compare` | Hangi secret adı hangi ortamda var |
| `kvm_list_secrets` | Ayarlardaki bir vault'un secret adları; etkinlik, güncelleme ve bitiş tarihiyle |

`hfm_scan` ve `hfm_diff`, web sayfasının başlattığı işlerin aynısıdır ve **İşler** sekmesinde görünür. hfm aynı anda tek
diff veya apply çalıştırır; asistanın `hfm_diff`'i sürerken beklemeniz veya işi oradan durdurmanız gerekir.

## Ne korunuyor, ne korunmuyor

- `palamar mcp`, palamar API'sinin yalnızca kodda sabitlenmiş kısa bir listesini çağırabilir. Release apply etmek,
  chart sürümü değiştirmek, secret değeri okumak, her türlü yazma ve pgp'nin tamamı bu listede yoktur.
- Yanıtlarda seçilmiş alanlar bulunur. Helmfile'daki ortam değerleri ve secret etiketleri dışarıda bırakılır.
- Yalnızca palamar ayarlarındaki vault'lar listelenebilir.
- Diff'in değişen satırları varsayılan olarak kapalıdır. Kubernetes Secret'ları her zaman gizlenir, ama doğrudan
  ConfigMap'e veya env değerine yazılmış bir parola Secret değildir. `palamar mcp --diff-text` satırları açar ve
  kimlik bilgisine benzeyen değerleri maskeler. Maskeleme adlara bakar, garanti değildir.
- Asistanın okudukları (release, cluster, vault ve secret adları, hata mesajları) model sağlayıcısına gider.
  Şirket cluster'ı için bunun uygun olduğundan emin olun.
- Bu bir sandbox değildir. Bilgisayarınızda komut çalıştırabilen bir asistan `kubectl`'i, `az`'yi veya palamar'ın
  API'sini MCP olmadan da çağırabilir. Prod için asıl sınır, çalıştığı hesaba verdiğiniz yetkidir.

## Yeni araç eklemek

Her palamar aracı `internal/mcp` içinde bir `module`'dür: adı, API başlığı, çağırabileceği yollar ve MCP araçlarını
kaydeden bir fonksiyon. Bunu `modules()` listesine ekleyin. Listede olmayan yollar reddedilir.
