"""Intentionally unsafe: the seeded SAST finding for the scan-gate demonstration."""
import yaml


def load_config(text):
    return yaml.load(text, Loader=yaml.Loader)
