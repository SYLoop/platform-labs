# LoRA fine-tune on GPU: before/after evaluation

Same task, prompts, test set (480 official BANKING77 test messages, 12 intents, 6 confusable pairs), probe and greedy decoding as the CPU track (`docs/evidence/lora/`). Multi-seed rows show mean ± sample standard deviation (min-max); the seed also draws the 40/intent training sample.

| model | configuration | seeds | strict acc | lenient acc | macro F1 | invalid replies | probe acc | train s | peak VRAM MB (train) |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|
| Qwen2.5-0.5B-Instruct (CPU fp32, reference) | LoRA r=16, q/k/v/o only | 1 | 0.898 | 0.898 | 0.902 | 0.010 | 0.833 | 548.5 | - |
| Qwen2.5-0.5B-Instruct (bfloat16) | base (no adapter) | 1 | 0.350 | 0.356 | 0.320 | 0.121 | 0.800 | - | - |
| Qwen2.5-0.5B-Instruct (bfloat16) | LoRA r=16, q/k/v/o only | 1 | 0.881 | 0.881 | 0.885 | 0.010 | 0.817 | 45.8 | 2981 |
| LFM3-1.7B (bfloat16) | base (no adapter) | 1 | 0.260 | 0.408 | 0.296 | 0.504 | 0.283 | - | - |
| LFM3-1.7B (bfloat16) | LoRA r=16, q/k/v/o only | 1 | 0.892 | 0.892 | 0.892 | 0.002 | 0.850 | 41.2 | 5946 |
| LFM3-1.7B (bfloat16) | LoRA r=16, attn+MLP | 3 | 0.909 ± 0.005 (0.904-0.915) | 0.911 ± 0.006 (0.904-0.917) | 0.911 ± 0.004 (0.907-0.915) | 0.004 ± 0.002 (0.002-0.006) | 0.983 ± 0.029 (0.950-1.000) | 61.7 ± 0.6 (61.2-62.3) | 7423 |
| Gemma 4 E4B-it (nf4 4-bit) | base (no adapter) | 1 | 0.748 | 0.748 | 0.726 | 0.000 | 1.000 | - | - |
| Gemma 4 E4B-it (nf4 4-bit) | LoRA r=16, attn+MLP | 3 | 0.917 ± 0.004 (0.912-0.921) | 0.917 ± 0.004 (0.912-0.921) | 0.916 ± 0.004 (0.912-0.920) | 0.000 ± 0.000 (0.000-0.000) | 1.000 ± 0.000 (1.000-1.000) | 166.0 ± 2.3 (163.9-168.5) | 19930 |

Training: rank 16, alpha 32, lr 0.0002, 2 epochs, effective batch 8 (micro 4 x accumulation 2), 40 examples/intent, AdamW, linear warmup 6% then linear decay; adapter weights in float32. Hardware: NVIDIA GeForce RTX 3090, CUDA 13.2, torch 2.15.0+cu132.

| model | configuration | target modules | trainable params | total params |
|---|---|---|---:|---:|
| Qwen2.5-0.5B-Instruct | LoRA r=16, q/k/v/o only | `q_proj,k_proj,v_proj,o_proj` | 2,162,688 | 496,195,456 |
| LFM3-1.7B | LoRA r=16, q/k/v/o only | `q_proj,k_proj,v_proj,o_proj` | 2,342,912 | 1,731,144,448 |
| LFM3-1.7B | LoRA r=16, attn+MLP | `q_proj,k_proj,v_proj,o_proj,in_proj,out_proj,w1,w2,w3` | 16,105,472 | 1,744,907,008 |
| Gemma 4 E4B-it | LoRA r=16, attn+MLP | `re:model\.language_model\.layers\.\d+\.(self_attn\.[qkvo]_proj|mlp\.(gate|up|down)_proj)` | 34,881,536 | 5,758,539,040 |

## Per-intent strict accuracy (mean over seeds)

| intent | Qwen2.5-0.5B-Instruct base | Qwen2.5-0.5B-Instruct r16-qkvo | LFM3-1.7B base | LFM3-1.7B r16-qkvo | LFM3-1.7B r16-all | Gemma 4 E4B-it base | Gemma 4 E4B-it r16-all |
|---|---:|---:|---:|---:|---:|---:|---:|
| card_arrival | 0.175 | 0.825 | 0.725 | 0.875 | 0.883 | 0.400 | 0.917 |
| card_delivery_estimate | 0.250 | 0.700 | 0.450 | 0.775 | 0.842 | 0.700 | 0.833 |
| lost_or_stolen_card | 0.250 | 0.950 | 0.350 | 0.975 | 0.942 | 0.950 | 0.967 |
| compromised_card | 0.025 | 0.850 | 0.600 | 0.900 | 0.942 | 0.075 | 0.942 |
| declined_card_payment | 0.775 | 0.975 | 0.050 | 1.000 | 0.925 | 1.000 | 1.000 |
| declined_transfer | 0.850 | 0.775 | 0.400 | 0.750 | 0.875 | 0.675 | 0.817 |
| pending_transfer | 0.850 | 0.900 | 0.025 | 0.875 | 0.917 | 0.750 | 0.950 |
| transfer_not_received_by_recipient | 0.000 | 0.850 | 0.000 | 0.800 | 0.808 | 0.750 | 0.742 |
| exchange_rate | 0.675 | 1.000 | 0.350 | 0.975 | 1.000 | 1.000 | 1.000 |
| wrong_exchange_rate_for_cash_withdrawal | 0.325 | 0.950 | 0.000 | 0.950 | 0.942 | 0.875 | 0.983 |
| top_up_failed | 0.025 | 0.875 | 0.050 | 0.925 | 0.933 | 0.925 | 0.942 |
| top_up_reverted | 0.000 | 0.925 | 0.125 | 0.900 | 0.900 | 0.875 | 0.908 |

## Failure analysis (measured, attn+MLP LoRA vs the same model's base)

- **Qwen2.5-0.5B-Instruct** (LoRA r=16, q/k/v/o only, 1 seed(s)): worse than base on declined_transfer (0.85 -> 0.78); weakest after tuning: card_delivery_estimate 0.70, declined_transfer 0.78, card_arrival 0.82; top confusions summed over seeds: card_delivery_estimate -> card_arrival x12; declined_transfer -> declined_card_payment x6; card_arrival -> card_delivery_estimate x4; probe 0.800 -> 0.817.
- **LFM3-1.7B** (LoRA r=16, attn+MLP, 3 seed(s)): worse than base on no intent; weakest after tuning: transfer_not_received_by_recipient 0.81, card_delivery_estimate 0.84, declined_transfer 0.88; top confusions summed over seeds: card_delivery_estimate -> card_arrival x19; transfer_not_received_by_recipient -> pending_transfer x16; card_arrival -> card_delivery_estimate x11; probe 0.283 -> 0.983.
- **Gemma 4 E4B-it** (LoRA r=16, attn+MLP, 3 seed(s)): worse than base on transfer_not_received_by_recipient (0.75 -> 0.74); weakest after tuning: transfer_not_received_by_recipient 0.74, declined_transfer 0.82, card_delivery_estimate 0.83; top confusions summed over seeds: transfer_not_received_by_recipient -> pending_transfer x27; declined_transfer -> declined_card_payment x20; card_delivery_estimate -> card_arrival x20; probe 1.000 -> 1.000.
