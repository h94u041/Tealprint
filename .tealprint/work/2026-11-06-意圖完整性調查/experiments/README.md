# 實驗

只動暫存資料夾，不碰任何 repo，不呼叫模型。`out.txt` 是對 tig `v0.1.0` 跑的原始輸出。修正之後重跑，結果應該照[路線文件](../EVOLUTION_ROADMAP.md)改變。

## E1–E10：只用 tigwx

```sh
TIGWX=/path/to/tigwx node sem.mjs
```

| 編號 | 問題 |
|---|---|
| E1 | 從帳號刪除那句出發，會帶入共用檔案的其他意圖嗎 |
| E2 | 從共用檔案出發，回答什麼 |
| E3 | 用字找「刪除」會找到什麼 |
| E4 | 同一個 commit 標給兩句時，另一句會被帶入嗎 |
| E4b | 拒絕連結能把它排除嗎，代價是什麼（放在腳本最後跑） |
| E5 | `set -i i…#1` 回第 1 版嗎 |
| E6 | 同樣的查詢能重現嗎 |
| E7 | 未來版本寫的紀錄，v0.1.0 讀得過嗎 |
| E8 | 兩台機器一邊確認、一邊拒絕，合併後怎樣 |
| E9 | 有指令能說「這兩句並行」嗎 |
| E10 | 第一筆事件是未知種類，或 `proposed` 帶 `from`，看得到嗎 |

## E11：TealPrint 的規劃者

規劃者的答案是寫死的，**不是真模型**。它回答的是「規劃者把共用檔案列進 `files` 時會發生什麼」，不是「真模型會不會這樣列」。

用 `go test -overlay` 掛進去，不寫進 repo。先做一個 `overlay.json`，路徑換成你的絕對路徑：

```json
{"Replace": {"<TealPrint>/internal/plan/zz_sem_test.go": "<這個資料夾>/sem_plan_test.go"}}
```

```sh
TIGWX=/path/to/tigwx go test -overlay overlay.json ./internal/plan -run TestSemParallelIntents -v -count=1
```

**還沒修之前的已知結果**：沒列共用檔案時固定 0 個意圖；列了 `src/db.js` 時固定 2 個（訂單刪除、過期清除）。
