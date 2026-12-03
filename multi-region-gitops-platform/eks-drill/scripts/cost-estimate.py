#!/usr/bin/env python3
"""Per-hour and window cost of the drill, from AWS public price-list values.

Prices are us-west-2 on-demand, taken from the AWS Price List bulk files on
2026-12-03 (AmazonEC2 pub. 2026-12-01, AmazonEKS 2026-11-11, AWSELB
2026-11-25, AmazonVPC 2026-11-30). It is an ESTIMATE: it excludes taxes,
credits and usage-based items it cannot know (see EXTRAS).
Usage: scripts/cost-estimate.py [hours]   (default 4)
"""
import sys

PRICES = {  # USD
    "EKS control plane (per cluster-hour)": (0.10, 1),
    "EC2 t3.medium Linux (per instance-hour)": (0.0416, 2),
    "NAT gateway (per hour, single)": (0.045, 1),
    "ALB (per hour)": (0.0225, 1),
    "ALB LCU (per LCU-hour, ~1 LCU of probe traffic)": (0.008, 1),
    "Public IPv4, in use (per address-hour: NAT EIP + 2 ALB nodes)": (0.005, 3),
}
GP3_GB_MONTH = 0.08            # gp3 per GB-month
GB = 2 * 20 + 1                # 2 x 20 GiB node root volumes + 1 GiB ledger (256Mi PVC rounds to 1 GiB)
EXTRAS = {                     # worst-case, usage based
    "NAT data processed, ~3 GB of image pulls at $0.045/GB": 0.135,
    "CloudWatch Logs, 1-day retention, ~1 GB at $0.50/GB ingest": 0.50,
}

def main() -> None:
    hours = float(sys.argv[1]) if len(sys.argv) > 1 else 4.0
    hourly = 0.0
    print(f"{'item':66s} {'$/h':>8s}")
    for name, (price, qty) in PRICES.items():
        hourly += price * qty
        print(f"{name:66s} {price * qty:8.4f}")
    ebs = GP3_GB_MONTH * GB / 730
    hourly += ebs
    print(f"{'EBS gp3 (%d GB provisioned)' % GB:66s} {ebs:8.4f}")
    print(f"{'TOTAL per hour':66s} {hourly:8.4f}")
    base = hourly * hours
    extras = sum(EXTRAS.values())
    print(f"\nwindow {hours:g} h: compute+network+storage ${base:.2f}")
    for k, v in EXTRAS.items():
        print(f"  + {k}: ${v:.2f}")
    print(f"  = worst-case estimate ${base + extras:.2f} of the $100/month budget "
          f"({(base + extras):.1f}%)")

if __name__ == "__main__":
    main()
