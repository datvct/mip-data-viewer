import unittest

import cv2
import numpy as np

from contact_overlay import blue_corner_url_mask, compressed_url_mask


class AddressVariants(unittest.TestCase):
    def test_address_across_scales_positions_and_colours(self):
        for width in (500, 800, 1200):
            for side in ("left", "right"):
                for colour in ((220, 160, 115), (215, 60, 30)):
                    with self.subTest(width=width, side=side, colour=colour):
                        image = np.full((width, width, 3), 255, np.uint8)
                        x = 10 if side == "left" else int(.61 * width)
                        cv2.putText(image, "www.instrument.com", (x, int(.96*width)),
                                    0, width / 1000, colour, max(1, width // 500))
                        mask = blue_corner_url_mask(image)
                        self.assertIsNotNone(mask)
                        self.assertTrue(mask[image[:, :, 2] != 255].all())

    def test_compressed_address_over_grey_product(self):
        for text in ("www.example.com", "MODEL 123.45.67"):
            image = np.full((225, 225, 3), 160, np.uint8)
            cv2.putText(image, text, (25, 125), 0, .5, (255, 0, 0), 1,
                        cv2.LINE_AA)
            encoded = cv2.imencode(".jpg", image, [cv2.IMWRITE_JPEG_QUALITY, 80])[1]
            mask = compressed_url_mask(cv2.imdecode(encoded, 1))
            if text.startswith("www"):
                self.assertIsNotNone(mask)
                self.assertTrue(mask[122, 30])
                self.assertFalse(mask[:100].any())
            else:
                self.assertIsNone(mask)

    def test_five_pixel_address_with_chroma_bleed(self):
        image = np.full((220, 220, 3), 230, np.uint8)
        band = image[110:115, 70:135]
        band[:] = (240, 195, 195)
        glyph = np.array([[1,0,0,1,0,0,1], [1,0,0,1,0,0,1],
                          [1,0,1,0,1,0,1], [0,1,1,0,1,1,0],
                          [0,1,0,0,0,1,0]], bool)
        for x in (0, 7, 14):
            band[:, x:x+7][glyph] = (190, 65, 65)
        for x in (*range(24, 46, 4), 51, 56, 61):
            band[:, x] = (190, 65, 65)
        band[-1, 21] = (190, 65, 65)
        self.assertIsNone(compressed_url_mask(image))
        band[-1, 48] = (190, 65, 65)
        self.assertIsNotNone(compressed_url_mask(image))

    def test_plain_model_number_is_protected(self):
        image = np.full((500, 500, 3), 255, np.uint8)
        cv2.putText(image, "MODEL 12345", (300, 480), 0, .7, (200, 80, 30), 2)
        self.assertIsNone(blue_corner_url_mask(image))

    def test_inset_faded_domain_and_dark_panel(self):
        for y in (80, 430, 760):
            image = np.full((800, 800, 3), 255, np.uint8)
            cv2.putText(image, "www.example.com", (260, y), 0, .8,
                        (244, 220, 198), 2)
            mask = blue_corner_url_mask(image)
            self.assertIsNotNone(mask)
            self.assertTrue(mask[image[:, :, 2] != 255].all())
            image[image[:, :, 2] == 255] = 40
            self.assertIsNone(blue_corner_url_mask(image))

    def test_faint_tile_touching_blue_housing(self):
        from contact_overlay import translucent_footer_banner

        image = np.full((500, 500, 3), 255, np.uint8)
        image[80:437, 150:360] = (150, 95, 65)
        image[434:468, 275:309] = (226, 209, 187)
        self.assertIsNone(translucent_footer_banner(image))
        cv2.putText(image, "www.example.com", (314, 456), 0, .62,
                    (229, 211, 193), 1)
        bounds = translucent_footer_banner(image)
        self.assertIsNotNone(bounds)
        left, top, right, bottom = bounds
        self.assertLessEqual(left, 275)
        self.assertGreater(top, 425)
        self.assertGreaterEqual(right, 485)
        self.assertGreaterEqual(bottom, 468)

    def test_compressed_caption_preserves_dark_foot(self):
        from contact_overlay import small_margin_strokes

        image = np.full((284, 284, 3), 255, np.uint8)
        image[225:231, 207:232] = 25
        self.assertIsNone(small_margin_strokes(image))
        cv2.putText(image, "www.example.com", (186, 228), 0, .32,
                    (205, 155, 110), 1, cv2.LINE_AA)
        image = cv2.imdecode(cv2.imencode(".jpg", image, [1, 88])[1], 1)
        mask = small_margin_strokes(image)
        self.assertIsNotNone(mask)
        self.assertTrue(mask[222:230, 240:].any())
        self.assertFalse(mask[image.max(axis=2) < 100].any())

    def test_compressed_caption_on_black_margin(self):
        from contact_overlay import small_margin_strokes

        image = np.zeros((300, 300, 3), np.uint8)
        image[260:] = 255
        image[200:222, 180:280] = 165
        cv2.putText(image, "www.example.com", (205, 234), 0, .32,
                    (120, 42, 12), 1, cv2.LINE_AA)
        image = cv2.imdecode(cv2.imencode(".jpg", image, [1, 90])[1], 1)
        mask = small_margin_strokes(image)
        self.assertIsNotNone(mask)
        self.assertFalse(mask[:222].any())
        self.assertTrue(mask[227:236].any())
        image[235:245] = 120
        self.assertIsNone(small_margin_strokes(image))

    def test_compressed_caption_on_shaded_margin(self):
        from contact_overlay import small_margin_strokes

        for tone in (95, 140, 190):
            image = np.full((500, 500, 3), tone, np.uint8)
            cv2.putText(image, "www.example.com", (320, 420), 0, .6,
                        (tone+20, tone-40, tone-60), 2, cv2.LINE_AA)
            image = cv2.imdecode(cv2.imencode(".jpg", image, [1, 87])[1], 1)
            mask = small_margin_strokes(image)
            self.assertIsNotNone(mask)
            self.assertFalse(mask[:390].any())
            image[:410] = 40
            self.assertIsNone(small_margin_strokes(image))

    def test_outlined_address_requires_detector_and_aligned_dots(self):
        from contact_overlay import outlined_domain_mask

        image = np.full((400, 400, 3), 80, np.uint8)
        boxes = np.zeros((400, 400), np.uint8)
        boxes[200:260, 20:380] = 255
        cv2.putText(image, "TEST   PANEL", (40, 242), 0, 1.1, (240,)*3, 2)
        self.assertIsNone(outlined_domain_mask(image, boxes))
        for x in (140, 335):
            cv2.rectangle(image, (x, 236), (x+7, 243), (255,)*3, 1)
        self.assertIsNone(outlined_domain_mask(image, None))
        mask = outlined_domain_mask(image, boxes)
        self.assertIsNotNone(mask)
        self.assertFalse(mask[boxes == 0].any())

    def test_wide_space_before_domain_dot(self):
        image = np.full((600, 600, 3), 255, np.uint8)
        colour = (230, 55, 30)
        cv2.putText(image, "www", (287, 580), 1, 2, colour, 2)
        x = 1 + np.where(image[:, :, 2] != 255)[1].max()
        cv2.putText(image, ".meter.com", (int(x)+7, 580), 1, 2, colour, 2)
        mask = blue_corner_url_mask(image)
        self.assertIsNotNone(mask)
        self.assertTrue(mask[image[:, :, 2] != 255].all())
