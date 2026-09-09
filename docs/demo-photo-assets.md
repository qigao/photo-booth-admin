# Photographic demo assets

Generated with the built-in image_gen tool for the private photo gallery. All depicted people are fictional adults. The three PNGs are copied into the local, Git-ignored `data/demo-photos/` directory and uploaded to the existing `picimpact-test` bucket under new order-owned paths on `files.my-photo.xyz`. Order reports were published through MQTT and classified as simulation.

Local assets:

- `data/demo-photos/peach-friends.png`
- `data/demo-photos/confetti-friends.png`
- `data/demo-photos/photo-corner.png`

`data/demo-photos/upload-manifest.json` records the corresponding order IDs and S3 keys. Open `/photos?source=simulation` to view the cards. Original generated files remain in the Codex generated_images directory.

## Generation prompts

1. Generate a single photorealistic landscape 4:3 demo photo for a photo booth gallery: two fictional adult friends laughing in a pastel peach studio, holding paper star props, warm soft professional lighting, candid happy portrait, no text no watermark. Save generated image for use in website demo.

2. Generate a single photorealistic landscape 4:3 demo photo for a photo booth gallery: three fictional adult friends posing playfully in front of a sage green backdrop with subtle golden confetti, soft studio light, stylish casual clothing, no text no watermark.

3. Generate a single photorealistic landscape 4:3 demo photo for a photo booth gallery: a festive empty photo corner with pastel balloons, flowers and a vintage instant camera on a wooden table, warm afternoon light, detailed editorial photography, no text no watermark.

All three previews were verified over authenticated HTTP as PNG images. Collection deletion was exercised on an older SVG-only demo order; these three photographic collections remain available.
