# Exports the dima806 FairFace ViT age + gender classifiers (pinned revisions) to ONNX with a softmax head and
# quantises them to int8 (dynamic, weights only). Used by update.sh: python export_vit.py <out dir>
import os, sys
import torch
from transformers import AutoModelForImageClassification
from onnxruntime.quantization import QuantType, quantize_dynamic

REVISIONS = {"age": "4e02ab8057ea7fd74b1670940995c5dfda3e6ec0", "gender": "a8e129dc622dafa08bd2ee2e0fd05759850ae14e"}
out = sys.argv[1]


class Softmax(torch.nn.Module):
    def __init__(self, m):
        super().__init__()
        self.m = m

    def forward(self, x):
        return torch.softmax(self.m(pixel_values=x).logits, -1)


for kind, rev in REVISIONS.items():
    m = AutoModelForImageClassification.from_pretrained(f"dima806/fairface_{kind}_image_detection", revision=rev).eval()
    f32 = os.path.join(out, f"fairface-{kind}-vit.fp32.onnx")
    torch.onnx.export(Softmax(m), torch.zeros(1, 3, 224, 224), f32, input_names=["pixel_values"], output_names=["probs"],
                      opset_version=17, dynamic_axes={"pixel_values": {0: "n"}, "probs": {0: "n"}}, dynamo=False)
    quantize_dynamic(f32, os.path.join(out, f"fairface-{kind}-vit.int8.onnx"), weight_type=QuantType.QInt8)
    os.remove(f32)
    print(kind, "exported")
