import unittest
from unittest.mock import patch

import cv2
import numpy as np

from contact_overlay import footer_tile_residue, guide_flat_footer_surface, translucent_footer_banner
from server import edge_watermark_mask, remove_watermark


class FooterBannerTests(unittest.TestCase):
    def test_address_touching_blue_housing(self):
        from contact_overlay import blue_corner_url_mask

        image = np.full((500, 500, 3), 255, np.uint8)
        image[100:490, 100:335] = (148, 118, 65)
        cv2.putText(image, "www.instrument.com", (270, 493),
                    cv2.FONT_HERSHEY_SIMPLEX, .62, (220, 50, 25), 1)
        mask = blue_corner_url_mask(image)
        self.assertIsNotNone(mask)
        self.assertFalse(mask[:470].any())
        self.assertTrue(mask[image[:, :, 0] == 220].all())


    def test_small_address_on_portrait_photo(self):
        image = np.full((900, 500, 3), 255, np.uint8)
        image[100:740, 100:390] = (10, 130, 240)
        cv2.putText(image, "www.instrument.com", (294, 780),
                    cv2.FONT_HERSHEY_SIMPLEX, .55, (230, 160, 110), 1)
        mask = edge_watermark_mask(image)
        self.assertIsNotNone(mask)
        self.assertFalse(mask[:740].any())
        self.assertTrue(mask[image[:, :, 0] == 230].all())

    def test_banner_above_large_white_margin(self):
        image = np.full((500, 500, 3), 255, np.uint8)
        image[275:310, 274:313] = (190, 95, 35)
        self.assertIsNone(translucent_footer_banner(image))
        cv2.putText(image, "www.sample.example.com", (315, 301),
                    cv2.FONT_HERSHEY_SIMPLEX, .50, (155, 80, 21), 1, cv2.LINE_AA)
        self.assertIsNotNone(translucent_footer_banner(image))

    def test_preserve_supported_foot_only(self):
        from contact_overlay import preserve_strip_details
        image = np.full((100, 300, 3), 255, np.uint8)
        image[:40] = 160
        result = image.copy()
        image[40:64, 148:152] = 170
        image[60:77, 136:164] = 80
        image[60:77, 200:228] = 80
        preserve_strip_details(image, result, (40, 20, 300, 80))
        self.assertEqual(result[50, 150, 1], 170)
        self.assertEqual(result[66, 150, 1], 80)
        self.assertEqual(result[66, 212, 1], 255)

    def test_match_footer_emblem_but_keep_blue_controls(self):
        from contact_overlay import matching_footer_logos
        image = np.full((400, 400, 3), 200, np.uint8)
        patch = np.full((44, 44, 3), (180, 70, 30), np.uint8)
        patch[:20, :20] = 200
        patch[34:38, 6:36] = 220
        image[80:124, 100:144] = patch
        image[150:194, 250:294] = (180, 70, 30)
        image[323:367, 203:247] = patch
        mask = matching_footer_logos(image, (200, 320, 400, 370))
        self.assertIsNotNone(mask)
        self.assertTrue(mask[110, 125])
        self.assertFalse(mask[160, 260])

    def test_recovers_attached_extension_but_not_detached_lettering(self):
        from contact_overlay import recover_footer_silhouette
        original = np.full((150, 250, 3), 255, np.uint8)
        original[60:94, 120:146] = 55
        original[94:108, 120:157] = 155
        original[108:114, 180:225] = 155
        result = original.copy()
        result[94:] = 255
        recover_footer_silhouette(original, result, (60, 90, 250, 130))
        self.assertEqual(result[104, 152, 0], 55)
        self.assertEqual(result[110, 190, 0], 255)

    def test_detects_blue_strip_even_when_it_is_darker_than_backdrop(self):
        image = np.full((500, 500, 3), (243, 248, 245), dtype=np.uint8)
        image[432:467, 274:313] = (190, 95, 35)
        image[432:467, 313:] = (251, 244, 234)
        cv2.putText(image, "sample.example.com", (315, 458),
                    cv2.FONT_HERSHEY_SIMPLEX, .50, (155, 80, 21), 1, cv2.LINE_AA)

        bounds = translucent_footer_banner(image)

        self.assertIsNotNone(bounds)
        left, top, right, bottom = bounds
        self.assertLessEqual(left, 274)
        self.assertLessEqual(top, 432)
        self.assertGreaterEqual(right, 478)
        self.assertGreaterEqual(bottom, 467)

    def test_flat_footer_guide_stops_at_confirmed_changes_in_surface(self):
        background = np.full((160, 200, 3), (70, 85, 100), dtype=np.uint8)
        background[:105, :130] = (165, 167, 170)
        bounds = (100, 80, 200, 130)
        for mirrored in (False, True):
            with self.subTest(mirrored=mirrored):
                image = background.copy()
                mask = np.zeros(image.shape[:2], dtype=np.uint8)
                mask[80:130, 100:] = 255
                image[mask != 0] = (180, 130, 55)
                if mirrored:
                    image, mask = cv2.flip(image, 1), cv2.flip(mask, 1)
                original = image.copy()
                original_mask = mask.copy()
                region = (0, 80, 100, 130) if mirrored else bounds

                self.assertTrue(guide_flat_footer_surface(image, mask, region))

                expected = background[:, ::-1] if mirrored else background
                restored = (original_mask != 0) & (mask == 0)
                self.assertEqual(np.count_nonzero(restored), 25 * 30)
                np.testing.assert_array_equal(image[restored], expected[restored])
                np.testing.assert_array_equal(image[~restored], original[~restored])

    def test_detects_dark_lettering_on_a_pale_strip_with_the_tile_off_center(self):
        background = np.full((500, 500, 3), (209, 217, 221), dtype=np.uint8)
        cv2.rectangle(background, (200, 375), (328, 426), (100, 100, 100), -1)
        background[20:145, 438:] = 253
        cv2.putText(background, "AB", (480, 58), cv2.FONT_HERSHEY_SIMPLEX,
                    .60, (130, 67, 20), 2, cv2.LINE_AA)
        overlay = background.copy()
        overlay[432:465, 200:] = (235, 232, 226)
        overlay[432:465, 200:236] = (185, 100, 40)
        cv2.putText(overlay, "www.example.com", (242, 454),
                    cv2.FONT_HERSHEY_SIMPLEX, .96, (130, 67, 20), 1, cv2.LINE_AA)
        marked = cv2.addWeighted(background, .13, overlay, .87, 0)
        marked[402:433, 205:229] = (146, 141, 130)
        _, jpeg = cv2.imencode(".jpg", marked, [cv2.IMWRITE_JPEG_QUALITY, 85])
        original = cv2.imdecode(jpeg, cv2.IMREAD_COLOR)

        self.assertIsNone(translucent_footer_banner(background))
        self.assertIsNotNone(edge_watermark_mask(original))
        for image in (original, cv2.flip(original, 1)):
            bounds = translucent_footer_banner(image)
            self.assertIsNotNone(bounds)
            self.assertLessEqual(bounds[1], 432)
            self.assertGreaterEqual(bounds[3], 465)
            raw, coverage, review = remove_watermark(image, None)
            self.assertEqual(coverage, "border")
            self.assertEqual(review, [])
            cleaned = cv2.imdecode(np.frombuffer(raw, np.uint8), cv2.IMREAD_COLOR)
            self.assertIsNone(translucent_footer_banner(cleaned))
            np.testing.assert_array_equal(cleaned[:bounds[1]], image[:bounds[1]])

        def remove_only_logo(image, bounds):
            left, top, _, bottom = bounds
            image[top:bottom, left:240] = background[top:bottom, left:240]

        with patch("server.repair_translucent_footer", side_effect=remove_only_logo):
            _, _, review = remove_watermark(original, None)
        self.assertTrue(any(x <= 720 <= x + width and y <= 895 <= y + height
                            for x, y, width, height in review))

    def test_preserves_grain_and_edges_under_a_translucent_strip(self):
        rng = np.random.default_rng(42)
        rows, columns = np.indices((500, 500))
        textured = 44 + np.where(rows > 454 - columns * .03, 0, 27)
        textured += rng.integers(-13, 14, textured.shape)
        background = np.repeat(textured.astype(np.uint8)[..., None], 3, axis=2)
        background[:, 405:] += 44
        background[:, 455:] += 27
        overlay = background.copy()
        overlay[432:465, 275:] = (222, 216, 210)
        overlay[432:465, 275:312] = (170, 85, 42)
        cv2.putText(overlay, "www.example.com", (317, 455),
                    cv2.FONT_HERSHEY_SIMPLEX, .61, (135, 62, 24), 1, cv2.LINE_AA)
        marked = cv2.addWeighted(background, .46, overlay, .54, 0)

        raw, coverage, review = remove_watermark(marked, None)
        self.assertEqual(coverage, "border")
        self.assertEqual(review, [])
        cleaned = cv2.imdecode(np.frombuffer(raw, np.uint8), cv2.IMREAD_COLOR)
        region = np.s_[435:462, 410:490]
        error = np.abs(cleaned[region].astype(np.int16) - background[region])
        self.assertLess(error.mean(), 8)
        np.testing.assert_array_equal(cleaned[:429], marked[:429])

    def test_detects_nearly_neutral_watermark_over_warm_wood(self):
        background = np.full((500, 500, 3), (58, 70, 92), dtype=np.uint8)
        background[:, 366:] = (182, 202, 218)
        background[:425, 85:424] = (44, 46, 48)
        overlay = background.copy()
        overlay[433:467, 275:] = (220, 217, 215)
        overlay[433:467, 275:312] = (160, 102, 66)
        cv2.putText(overlay, "www.example.com", (317, 455),
                    cv2.FONT_HERSHEY_SIMPLEX, .61, (123, 59, 49), 1, cv2.LINE_AA)
        marked = cv2.addWeighted(background, .68, overlay, .32, 0)
        _, jpeg = cv2.imencode(".jpg", marked, [cv2.IMWRITE_JPEG_QUALITY, 80])
        original = cv2.imdecode(jpeg, cv2.IMREAD_COLOR)

        self.assertIsNone(translucent_footer_banner(background))
        bounds = translucent_footer_banner(original)
        self.assertIsNotNone(bounds)
        self.assertLessEqual(bounds[0], 275)
        self.assertEqual(bounds[2], 500)
        self.assertIsNotNone(footer_tile_residue(original, original, bounds))
        raw, coverage, review = remove_watermark(original, None)
        self.assertEqual(coverage, "border")
        self.assertEqual(review, [])
        cleaned = cv2.imdecode(np.frombuffer(raw, np.uint8), cv2.IMREAD_COLOR)
        np.testing.assert_array_equal(cleaned[:425], original[:425])
        self.assertIsNone(footer_tile_residue(original, cleaned, bounds))

    def test_recovers_logo_joined_to_a_blue_tinted_strip(self):
        background = np.full((500, 500, 3), (80, 75, 72), dtype=np.uint8)
        desk = np.array([(0, 402), (237, 425), (403, 499), (0, 499)])
        cv2.fillPoly(background, [desk], (210, 222, 229))
        cv2.rectangle(background, (180, 235), (305, 436), (30, 28, 27), -1)
        marked = background.copy()
        marked[433:467, 275:] = (223, 200, 188)
        marked[433:467, 275:312] = (178, 96, 34)
        cv2.putText(marked, "www.example.com", (317, 455),
                    cv2.FONT_HERSHEY_SIMPLEX, .57, (140, 76, 39), 1, cv2.LINE_AA)
        _, jpeg = cv2.imencode(".jpg", marked, [cv2.IMWRITE_JPEG_QUALITY, 87])
        original = cv2.imdecode(jpeg, cv2.IMREAD_COLOR)

        bounds = translucent_footer_banner(original)
        self.assertIsNotNone(bounds)
        left, top, right, bottom = bounds
        self.assertLessEqual(left, 275)
        self.assertGreaterEqual(left, 265)
        self.assertGreaterEqual(right, 499)
        self.assertLessEqual(top, 433)
        self.assertGreaterEqual(bottom, 467)
        raw, coverage, review = remove_watermark(original, None)
        self.assertEqual(coverage, "border")
        self.assertEqual(review, [])
        cleaned = cv2.imdecode(np.frombuffer(raw, np.uint8), cv2.IMREAD_COLOR)
        np.testing.assert_array_equal(cleaned[:top], original[:top])
        logo = cleaned[437:463, 278:308].astype(np.int16)
        self.assertLess(np.mean(logo[:, :, 0] - logo[:, :, 2] > 28), .10)

        def remove_only_text(image, _bounds):
            image[430:470, 312:] = background[430:470, 312:]

        with patch("server.repair_translucent_footer", side_effect=remove_only_text):
            _, _, review = remove_watermark(original, None)
        self.assertTrue(any(x <= 550 <= x + width and y <= 900 <= y + height
                            for x, y, width, height in review))

    def test_removes_banner_that_blends_into_a_blue_background(self):
        background = np.full((420, 420, 3), (143, 66, 29), dtype=np.uint8)
        cv2.rectangle(background, (45, 40), (261, 387), (172, 183, 184), -1)
        cv2.rectangle(background, (226, 385), (252, 407), (25, 28, 23), -1)
        cv2.line(background, (300, 315), (320, 419), (214, 196, 168), 3)
        cv2.line(background, (371, 315), (369, 419), (193, 182, 160), 3)
        overlay = background.copy()
        overlay[363:392, 230:] = (222, 220, 213)
        overlay[363:392, 230:260] = (195, 164, 130)
        cv2.putText(overlay, "www.example.com", (262, 383),
                    cv2.FONT_HERSHEY_SIMPLEX, .45, (67, 42, 18), 1, cv2.LINE_AA)
        marked = cv2.addWeighted(background, .51, overlay, .49, 0)
        _, jpeg = cv2.imencode(".jpg", marked, [cv2.IMWRITE_JPEG_QUALITY, 72])
        original = cv2.imdecode(jpeg, cv2.IMREAD_COLOR)

        self.assertIsNone(translucent_footer_banner(background))
        for mirrored in (False, True):
            with self.subTest(mirrored=mirrored):
                image = cv2.flip(original, 1) if mirrored else original
                bounds = translucent_footer_banner(image)
                self.assertIsNotNone(bounds)
                left, top, right, bottom = bounds
                actual_start = 420 - right if mirrored else left
                self.assertAlmostEqual(actual_start, 230, delta=6)
                self.assertLessEqual(top, 363)
                self.assertGreaterEqual(bottom, 392)

                raw, coverage, review = remove_watermark(image, None)
                self.assertEqual(coverage, "border")
                self.assertEqual(review, [])
                cleaned = cv2.imdecode(np.frombuffer(raw, np.uint8), cv2.IMREAD_COLOR)
                self.assertIsNone(translucent_footer_banner(cleaned))
                np.testing.assert_array_equal(cleaned[:top], image[:top])
                if mirrored:
                    cleaned = cv2.flip(cleaned, 1)
                for section in (np.s_[364:391, 299:320], np.s_[364:391, 364:375]):
                    error = np.abs(cleaned[section].astype(np.int16) - background[section])
                    self.assertLess(error.mean(), 15)

    def test_removes_compressed_banner_across_two_surfaces(self):
        background = np.full((320, 320, 3), (180, 186, 195), dtype=np.uint8)
        for row in range(220, 320):
            background[row, 55:row - 60] = (71, 75, 79)
        overlay = background.copy()
        overlay[275:299, 173:] = 220
        overlay[275:299, 173:196] = (205, 144, 65)
        cv2.putText(overlay, "www.example.com", (199, 292),
                    cv2.FONT_HERSHEY_SIMPLEX, .39, (90, 81, 76), 1, cv2.LINE_AA)
        marked = cv2.addWeighted(background, .52, overlay, .48, 0)
        _, jpeg = cv2.imencode(".jpg", marked, [cv2.IMWRITE_JPEG_QUALITY, 75])
        original = cv2.imdecode(jpeg, cv2.IMREAD_COLOR)

        self.assertIsNone(translucent_footer_banner(background))
        bounds = translucent_footer_banner(original)
        self.assertIsNotNone(bounds)
        left, top, right, bottom = bounds
        self.assertLessEqual(left, 173)
        self.assertLessEqual(top, 275)
        self.assertGreaterEqual(right, 312)
        self.assertGreaterEqual(bottom, 299)

        raw, coverage, review = remove_watermark(original, None)
        self.assertEqual(coverage, "border")
        self.assertEqual(review, [])
        cleaned = cv2.imdecode(np.frombuffer(raw, np.uint8), cv2.IMREAD_COLOR)
        self.assertIsNone(translucent_footer_banner(cleaned))
        unchanged = np.ones(original.shape[:2], dtype=bool)
        unchanged[top:bottom, left:right] = False
        np.testing.assert_array_equal(cleaned[unchanged], original[unchanged])

        middle_row = cleaned[284].mean(axis=1)
        transition = int(np.argmax(middle_row[6:] - middle_row[:-6])) + 3
        self.assertAlmostEqual(transition, 224, delta=3)


class PaleAddressTests(unittest.TestCase):
    def test_faded_address_with_two_dots(self):
        from contact_overlay import blue_corner_url_mask
        image = np.full((600, 600, 3), 255, np.uint8)
        cv2.putText(image, 'www.test.com', (380, 585), 0, .85,
                    (210, 160, 125), 2, cv2.LINE_AA)
        mask = blue_corner_url_mask(image)
        self.assertIsNotNone(mask)
        self.assertFalse(mask[:550].any())

    def test_upper_caption_over_panel(self):
        from contact_overlay import smooth_upper_caption
        image = np.full((500, 500, 3), 255, np.uint8)
        image[30:150, 300:440] = 45
        image[60:95, 274:313] = (190, 95, 35)
        self.assertIsNone(translucent_footer_banner(image))
        image[60:95, 313:] = (188, 175, 170)
        cv2.putText(image, "sample.example.com", (315, 86), 0, .50,
                    (155, 80, 21), 1, cv2.LINE_AA)
        bounds = translucent_footer_banner(image)
        self.assertIsNotNone(bounds)
        self.assertLess(bounds[1], 60)
        result = image.copy()
        image[60:95, 313:440] = 110
        smooth_upper_caption(image, result, bounds)
        self.assertTrue((result[70:90, 350:410] == 45).all())
        np.testing.assert_array_equal(result[150:], image[150:])


class DeviceEdgeTests(unittest.TestCase):
    def test_parallel_edges_across_tile(self):
        from contact_overlay import slanted_edges_cross_tile
        image = np.full((320, 400, 3), 240, np.uint8)
        bounds = (160, 210, 400, 270)
        cv2.line(image, (100, 213), (220, 243), (25,)*3, 2)
        self.assertFalse(slanted_edges_cross_tile(image, bounds))
        cv2.line(image, (100, 231), (220, 261), (25,)*3, 2)
        self.assertTrue(slanted_edges_cross_tile(image, bounds))
        self.assertTrue(slanted_edges_cross_tile(image[:, ::-1], (0, 210, 240, 270)))


class CrossingBannerTests(unittest.TestCase):
    def test_stronger_machine_seam_inside_address(self):
        from contact_overlay import footer_from_horizontal_edges
        image = np.full((200, 1000, 3), 90, np.uint8)
        image[65:136, 550:] = 180
        image[120:136, 550:850] = 35
        image[136:, 550:850] = 5
        image[65:136, 550:621] = (150, 90, 60)
        cv2.putText(image, 'www.example.com', (630, 112),
                    0, 1.15, (110, 65, 45), 3, cv2.LINE_AA)
        ink = (image[:, :, 0] > image[:, :, 2]).astype(np.uint8)
        bounds = footer_from_horizontal_edges(image, ink, 800)
        self.assertIsNotNone(bounds)
        self.assertGreaterEqual(bounds[3], 936)


class FooterDomainTests(unittest.TestCase):
    def test_repair_only_isolated_domain(self):
        from image_review import Word, repair_footer_domains

        image = np.full((500, 500, 3), 255, np.uint8)
        cv2.putText(image, "www.example.com", (180, 367), 0, 1, (90, 90, 90), 2)
        box = (546, 1035, 834, 93)
        with patch("image_review.read_words", return_value=[Word("CD771", 90, box)]):
            self.assertIsNone(repair_footer_domains(image))
        with patch("image_review.read_words", return_value=[Word("www.example.com", 90, box)]):
            repaired = repair_footer_domains(image)
            self.assertTrue(np.all(repaired == 255))
            image[290:380, 200:245] = 30
            self.assertIsNone(repair_footer_domains(image))

    def test_dark_panel_requires_ocr_domain(self):
        from image_review import Word, repair_tinted_domains

        image = np.full((500, 500, 3), 30, np.uint8)
        cv2.putText(image, "www.example.com", (180, 367), 0, 1, (30, 35, 48), 2)
        box = (180, 340, 285, 40)
        with patch("image_review.read_words", return_value=[Word("MODEL", 90, box)]):
            self.assertIsNone(repair_tinted_domains(image))
        with patch("image_review.read_words", return_value=[Word("www.example.com", 90, box)]):
            repaired = repair_tinted_domains(image)
            self.assertIsNotNone(repaired)
            self.assertTrue(np.all(repaired == 30))
