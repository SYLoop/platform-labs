# LoRA fine-tune: before/after evaluation

Task: route BANKING77 customer messages to one of 12 intents (6 confusable pairs), 480 official test messages; greedy decoding. Probe: 60 generated arithmetic/copy questions asked without the router prompt (capability retention).

| configuration | strict acc | lenient acc | invalid replies | macro F1 | probe acc | train s | eval s |
|---|---:|---:|---:|---:|---:|---:|---:|
| base (no adapter) | 0.3479 | 0.3542 | 0.1292 | 0.3206 | 0.8167 | - | 95.2 |
| LoRA r=16, 40/intent (main) | 0.8979 | 0.8979 | 0.0104 | 0.9025 | 0.8333 | 548.5 | 93.6 |
| LoRA r=4, 40/intent (ablation) | 0.8333 | 0.8333 | 0.0063 | 0.8365 | 0.8333 | 532.5 | 104.1 |
| LoRA r=16, 10/intent (ablation) | 0.7625 | 0.7625 | 0.0292 | 0.7704 | 0.8000 | 132.1 | 92.7 |

## Training configurations

| configuration | rank | alpha | lr | epochs | batch | examples | steps | tokens | trainable params | tokens/s | first loss | final loss (last 10) | peak RSS MB |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| LoRA r=16, 40/intent (main) | 16 | 32 | 0.0002 | 2 | 8 | 480 | 120 | 106584 | 2,162,688 | 194.3 | 0.35529 | 0.07369 | 6144 |
| LoRA r=4, 40/intent (ablation) | 4 | 8 | 0.0002 | 2 | 8 | 480 | 120 | 106584 | 540,672 | 200.2 | 0.35529 | 0.11944 | 6365 |
| LoRA r=16, 10/intent (ablation) | 16 | 32 | 0.0002 | 2 | 8 | 120 | 30 | 26500 | 2,162,688 | 200.6 | 0.2529 | 0.15221 | 6105 |

Base model `Qwen/Qwen2.5-0.5B-Instruct` at revision `7ae557604adf67be50417f59c2c2f167def9a775`; LoRA on `q_proj,k_proj,v_proj,o_proj`, dropout 0.05, AdamW, linear warmup 6% then linear decay, float32; hardware: cpu only, 6 torch threads, torch 2.15.0+cpu.

## Per-intent strict accuracy

| intent | base (no adapter) | LoRA r=16, 40/intent (main) | LoRA r=4, 40/intent (ablation) | LoRA r=16, 10/intent (ablation) |
|---|---:|---:|---:|---:|
| card_arrival | 0.200 | 0.850 | 0.750 | 0.725 |
| card_delivery_estimate | 0.250 | 0.750 | 0.725 | 0.450 |
| lost_or_stolen_card | 0.250 | 0.950 | 0.900 | 0.675 |
| compromised_card | 0.025 | 0.875 | 0.850 | 0.775 |
| declined_card_payment | 0.725 | 1.000 | 0.925 | 0.925 |
| declined_transfer | 0.850 | 0.825 | 0.675 | 0.650 |
| pending_transfer | 0.850 | 0.900 | 0.750 | 0.650 |
| transfer_not_received_by_recipient | 0.000 | 0.825 | 0.825 | 0.925 |
| exchange_rate | 0.675 | 1.000 | 0.975 | 1.000 |
| wrong_exchange_rate_for_cash_withdrawal | 0.325 | 0.975 | 0.900 | 0.725 |
| top_up_failed | 0.025 | 0.925 | 0.800 | 0.725 |
| top_up_reverted | 0.000 | 0.900 | 0.925 | 0.925 |

## Failure analysis (measured, main configuration vs base)

- Intents where the fine-tune was WORSE than the base model: declined_transfer (0.85 -> 0.82).
- Intents with no change: none.
- Weakest intents after tuning: card_delivery_estimate 0.75, declined_transfer 0.82, transfer_not_received_by_recipient 0.82.
- Remaining confusions (gold -> predicted, count): card_delivery_estimate -> card_arrival x10; declined_transfer -> declined_card_payment x6; transfer_not_received_by_recipient -> pending_transfer x5; pending_transfer -> transfer_not_received_by_recipient x4; top_up_reverted -> top_up_failed x4.
- General-capability probe (no router prompt, adapter active): 0.817 -> 0.833 (+0.017); by kind: add 0.90 -> 0.95; copy_last_word 0.55 -> 0.60; multiply 1.00 -> 0.95.
