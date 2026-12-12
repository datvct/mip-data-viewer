import base64
import json
import unittest
from io import BytesIO
from unittest.mock import patch

import cv2
import numpy as np

import server
from image_review import Word, check_faint_text, compare_images
from repeated_watermark import repeat_review_mask, restore_flat_stamp_surface
from text_watermark import retry_tiled_light_residue, tiled_light_pattern, tiled_light_residue, undo_light_overlay


class WatermarkReviewTests(unittest.TestCase):
    def test_large_corner_sale_seal_preserves_red_controls(self):
        image = np.full((500, 500, 3), 255, np.uint8)
        red = (0, 0, 220)
        cv2.circle(image, (80, 85), 70, red, -1)
        cv2.circle(image, (420, 85), 70, red, -1)
        self.assertIsNone(server.red_corner_stamp_mask(image))
        cv2.circle(image, (80, 85), 57, (255, 255, 255), 4)
        cv2.putText(image, "SALE", (42, 94), cv2.FONT_HERSHEY_SIMPLEX,
                    .9, (255, 255, 255), 3)
        for source in (image, cv2.flip(image, 1)):
            mask = server.red_corner_stamp_mask(source)
            self.assertIsNotNone(mask)
            self.assertEqual(np.count_nonzero(mask[85, [80, 420]]), 1)
            self.assertTrue(mask[85, 80 if source is image else 419])

    def test_retaining_verified_original_returns_lossless_webp(self):
        original = np.full((16, 16, 4), 255, dtype=np.uint8)
        original[:, :8, 3] = 64
        _, png = cv2.imencode(".png", original)

        for retain_clean, expected_status in ((False, 204), (True, 200)):
            with self.subTest(retain_clean=retain_clean):
                body = json.dumps({
                    "image": base64.b64encode(png).decode("ascii"),
                    "engine": "hybrid",
                    "retain_clean": retain_clean,
                }).encode()
                handler = object.__new__(server.Handler)
                handler.path = "/inpaint"
                handler.headers = {"Content-Length": str(len(body))}
                handler.rfile = BytesIO(body)
                with patch.object(handler, "reply") as reply, \
                     patch.object(server, "remove_watermark", return_value=(None, None, [])), \
                     patch.object(server, "verify_watermark_output", return_value=([], "clear")):
                    handler.do_POST()
                self.assertEqual(reply.call_args.args[0], expected_status)
                if retain_clean:
                    encoded = np.frombuffer(reply.call_args.args[1], dtype=np.uint8)
                    saved = cv2.imdecode(encoded, cv2.IMREAD_UNCHANGED)
                    np.testing.assert_array_equal(saved, original)

    def test_repeated_corner_logo_finds_partial_fade_on_equipment(self):
        clean = np.full((500, 500, 3), 255, dtype=np.uint8)
        clean[145:385, 120:386] = (90, 83, 80)
        cv2.putText(clean, "AB123", (181, 344), cv2.FONT_HERSHEY_SIMPLEX,
                    .9, (235, 235, 235), 2)
        shape = np.zeros((53, 87), np.uint8)
        cv2.ellipse(shape, (43, 26), (40, 23), 0, 0, 360, 255, 2)
        cv2.putText(shape, "DX", (20, 36), cv2.FONT_HERSHEY_SIMPLEX, .85, 255, 2)
        ink = np.array([218, 147, 35], dtype=np.float32)
        original = clean.copy()
        corner = original[16:69, 401:488]
        corner[shape > 0] = ink
        interior = np.s_[205:321, 158:348]
        opacity = cv2.resize(shape, (190, 116)).astype(np.float32)[..., None] / 255
        original[interior] = np.rint(clean[interior] * (1 - .20 * opacity) + .20 * opacity * ink)
        faded = clean.copy()
        opacity[:, 100:] = 0
        faded[interior] = np.rint(clean[interior] * (1 - .09 * opacity) + .09 * opacity * ink)

        review = repeat_review_mask(original, faded)

        self.assertIsNotNone(review)
        self.assertTrue(review[172:268, 133:218].any())
        self.assertFalse(review[270:].any())
        self.assertIsNone(repeat_review_mask(original, clean))

    def test_third_check_boosts_faint_blue_url_and_maps_its_location(self):
        image = np.full((160, 280, 3), 220, dtype=np.uint8)
        cv2.putText(image, "www.example.com", (12, 135), cv2.FONT_HERSHEY_SIMPLEX,
                    .7, (220, 214, 205), 2)
        review = np.zeros((80, 140), np.uint8)

        def recognize(enhanced):
            self.assertEqual(enhanced.ndim, 2)
            self.assertGreater(int(np.ptp(enhanced[108:141])), 100)
            return [Word("www.example.com", 90, (12, 112, 202, 25))]

        with patch("image_review.read_words", side_effect=recognize):
            self.assertTrue(check_faint_text(image, review))
        self.assertEqual(cv2.boundingRect(review), (6, 56, 101, 13))

    def test_dilation_cannot_merge_repeated_product_labels(self):
        from text_watermark import expand_repeated_strokes
        strokes = np.zeros((640, 640), np.uint8)
        for x in (40, 240, 440):
            strokes[180:500:7, x:x+150] = 255
        self.assertLess(np.count_nonzero(strokes), .18 * strokes.size)
        self.assertIsNone(expand_repeated_strokes(strokes))
        strokes[245:] = 0
        self.assertIsNotNone(expand_repeated_strokes(strokes))

    def test_contact_icons_over_product_edge_without_yolo_box(self):
        image = np.full((440, 440, 3), (49, 75, 114), np.uint8)
        image[:407, 46:250] = (165, 190, 211)
        image[407:411, 46:250] = 15
        white = (255, 255, 255)
        for y, label in [(404, "0123 456 789 - 0123 456 789"), (421, "example.org")]:
            cv2.circle(image, (34, y), 6, white, 1, cv2.LINE_AA)
            cv2.putText(image, label, (44, y+3), cv2.FONT_HERSHEY_SIMPLEX,
                        .34, white, 1, cv2.LINE_AA)
        boxes = np.zeros(image.shape[:2], np.uint8)
        mask = server.pale_overlay_mask(image, boxes)
        self.assertIsNotNone(mask)
        self.assertTrue(mask[401:408, 110:165].any())
        self.assertTrue(mask[417:426, 45:90].any())
        self.assertFalse(mask[:390].any())
        image[414:] = (49, 75, 114)
        self.assertIsNone(server.pale_overlay_mask(image, boxes))

    def test_separate_white_emblem_and_contact_rows(self):
        image = np.full((450, 450, 3), (95, 145, 120), np.uint8)
        image[320:] = (42, 73, 100)
        image[120:417, 80:270] = (155, 185, 200)
        white = (245, 245, 245)
        cv2.ellipse(image, (370, 58), (24, 34), 0, 0, 360, white, 1)
        for text, pos in [("EXAMPLE", (329, 108)),
                          ("0123 456 789", (34, 415)),
                          ("example.org", (34, 433))]:
            cv2.putText(image, text, pos, cv2.FONT_HERSHEY_SIMPLEX,
                        .46, white, 1, cv2.LINE_AA)
        boxes = np.zeros(image.shape[:2], np.uint8)
        boxes[20:115, 320:420] = 255
        boxes[400:441, 25:180] = 255
        mask = server.pale_overlay_mask(image, boxes)
        self.assertIsNotNone(mask)
        self.assertTrue(mask[24, 370])
        self.assertTrue(mask[405:416].any())
        self.assertTrue(mask[425:435].any())
        self.assertFalse(mask[120:395].any())

    def test_pale_caption_can_seed_mask_without_covering_product(self):
        image = np.full((400, 500, 3), (185, 210, 242), np.uint8)
        cv2.putText(image, "example.com", (230, 370),
                    cv2.FONT_HERSHEY_SIMPLEX, .7, (245, 250, 255), 2)
        image[50:95, 210:330] = (30, 40, 210)
        detections = np.zeros(image.shape[:2], np.uint8)
        detections[340:390, 220:420] = 255
        detections[50:95, 210:330] = 255
        mask = server.pale_overlay_mask(image, detections)
        self.assertIsNotNone(mask)
        self.assertTrue(mask[350:375].any())
        self.assertFalse(mask[:300].any())
        self.assertIsNone(server.pale_overlay_mask(image, None))

    def test_second_scan_ignores_unrelated_product_label(self):
        image = np.zeros((120, 200, 3), np.uint8)
        marks = np.zeros(image.shape[:2], np.uint8)
        marks[90:110, 100:180] = 255
        boxes = marks.copy()
        boxes[20:50, 30:60] = 255
        review = np.zeros_like(marks)
        with patch.object(server.watermark_models, "detect", return_value=boxes):
            self.assertTrue(server.review_detector_output(image, image, marks, review))
        np.testing.assert_array_equal(review, marks)

    def test_lost_product_edge_inside_banner(self):
        from image_review import check_structure
        original = np.zeros((140, 220, 3), np.uint8)
        original[70:] = 200
        result = original.copy()
        result[60:80, 80:140] = 0
        marks = np.zeros(original.shape[:2], np.uint8)
        marks[60:80, 80:140] = 255
        review = np.zeros_like(marks)
        check_structure(original, result, marks, review)
        self.assertTrue(review[68:72, 90:130].any())

    def test_verification_cannot_pass_when_third_check_fails(self):
        image = np.full((160, 280, 3), 255, dtype=np.uint8)
        with patch("image_review.read_words", side_effect=[[], None]):
            regions, status = server.verify_watermark_output(image, image.copy())

        self.assertEqual(regions, [])
        self.assertEqual(status, "unknown")

    def test_independent_review_finds_url_outside_detected_regions(self):
        image = np.full((160, 280, 3), 255, dtype=np.uint8)
        marks = np.zeros(image.shape[:2], np.uint8)
        with patch("image_review.read_words", return_value=[Word("www.example.com", 92, (12, 125, 106, 14))]):
            review, completed = compare_images(image, image.copy(), marks)

        self.assertTrue(completed)
        self.assertEqual(cv2.boundingRect(review), (12, 125, 106, 14))

    def test_independent_review_finds_lost_model_and_marks_ocr_failure(self):
        original = np.full((160, 280, 3), 50, dtype=np.uint8)
        cv2.putText(original, "AB123", (30, 64), cv2.FONT_HERSHEY_SIMPLEX, .8, (245,) * 3, 2)
        result = np.full_like(original, 50)
        marks = np.zeros(original.shape[:2], np.uint8)
        with patch("image_review.read_words", side_effect=[[Word("AB123", 94, (28, 44, 82, 24))], []]):
            review, completed = compare_images(original, result, marks)
        self.assertTrue(completed)
        self.assertEqual(review[55, 30], 255)

        with patch("image_review.read_words", return_value=None):
            _, completed = compare_images(original, result, marks)
        self.assertFalse(completed)

    def test_independent_review_detects_logo_shape_that_survives_faded(self):
        original = np.full((160, 280, 3), 255, dtype=np.uint8)
        cv2.putText(original, "LOGO", (30, 64), cv2.FONT_HERSHEY_SIMPLEX, 1, (145, 95, 65), 2)
        result = np.rint(.45 * original + .55 * 255).astype(np.uint8)
        marks = np.zeros(original.shape[:2], np.uint8)
        marks[38:70, 25:120] = 255
        with patch("image_review.read_words", return_value=[]):
            review, completed = compare_images(original, result, marks)
        self.assertTrue(completed)
        self.assertTrue(review[38:70, 25:120].any())

    def test_isolated_mark_uses_flat_background_without_touching_device(self):
        image = np.full((320, 420, 3), 255, dtype=np.uint8)
        image[105:290, 100:319] = (65, 62, 58)
        cv2.putText(image, "SAMPLE", (18, 52), cv2.FONT_HERSHEY_SIMPLEX,
                    .8, (173, 93, 36), 2)
        mask = server.edge_watermark_mask(image)
        self.assertIsNotNone(mask)

        with patch.object(server, "restore_masked") as inpaint:
            output = server.restore_flat_edges(image, mask, "hybrid")

        inpaint.assert_not_called()
        np.testing.assert_array_equal(output[:100], 255)
        np.testing.assert_array_equal(output[105:290], image[105:290])

    def test_blue_corner_mark_is_removed_next_to_a_dark_device_edge(self):
        image = np.full((600, 600, 3), 255, dtype=np.uint8)
        image[91:420, 125:530] = (82, 77, 71)
        cv2.ellipse(image, (505, 52), (54, 33), -12, 0, 360, (210, 125, 20), 4, cv2.LINE_AA)
        cv2.putText(image, "logo", (473, 62), cv2.FONT_HERSHEY_SIMPLEX,
                    .85, (210, 125, 20), 3, cv2.LINE_AA)
        original = image.copy()
        review, _ = server.review_watermark_mask(image, None, None)
        self.assertTrue(review[20:88, 450:561].any())

        cleaned, removed = server.remove_framed_corner_badges(image, "opencv")
        review, _ = server.review_watermark_mask(cleaned, None, None)

        self.assertTrue(removed)
        self.assertFalse(review[20:88, 450:561].any())
        np.testing.assert_array_equal(cleaned[91:420, 125:530], original[91:420, 125:530])

    def test_corner_badge_with_deep_overlap_uses_local_inpainting(self):
        image = np.full((600, 600, 3), 255, dtype=np.uint8)
        image[132:400, 350:519] = 85
        image[100:164, 449:548] = (25, 125, 245)

        def restore_region(source, mask):
            self.assertEqual(cv2.boundingRect(mask), (446, 97, 105, 70))
            repaired = source.copy()
            repaired[mask != 0] = 255
            return repaired

        with patch.object(server, "restore_with_lama", side_effect=restore_region) as restore:
            removed = server.remove_badge_touching_device(image, 449, 100, 99, 64, 6, True, "hybrid")

        self.assertTrue(removed)
        restore.assert_called_once()
        np.testing.assert_array_equal(image[168:400, 350:519], 85)

    def test_badge_with_compressed_top_fringe_near_dark_device(self):
        image = np.full((600, 600, 3), 255, dtype=np.uint8)
        image[143:350, 150:466] = 35
        image[85, 482:504] = (224, 248, 255)
        cv2.rectangle(image, (470, 86), (569, 150), (0, 110, 245), 1)
        image[123:151, 470:570] = (0, 110, 245)
        image[130:144, 494:541] = 255
        result, removed = server.remove_framed_corner_badges(image, "opencv")
        self.assertTrue(removed)
        self.assertTrue((result[85:151, 470:570] == 255).all())
        self.assertTrue((result[143:350, 150:466] == 35).all())

    def test_corner_badge_with_short_colored_band_and_light_lettering(self):
        image = np.full((600, 600, 3), 255, dtype=np.uint8)
        orange = (15, 115, 245)
        cv2.rectangle(image, (451, 92), (551, 155), orange, 1)
        image[130:156, 451:552] = orange
        image[138:151, 478:532] = 255
        image[163:260, 420:505] = 90

        result, removed = server.remove_framed_corner_badges(image, "opencv")

        self.assertTrue(removed)
        self.assertFalse(np.ptp(result[92:156, 451:552], axis=2).any())
        np.testing.assert_array_equal(result[163:], image[163:])

    def test_badge_frame_connected_to_colored_product_detail_is_flagged(self):
        image = np.full((600, 600, 3), 255, dtype=np.uint8)
        blue = (205, 95, 20)
        image[141:184, 420:481] = (60, 75, 149)
        image[93:166, 452:553] = 255
        cv2.rectangle(image, (452, 93), (552, 165), blue, 2)
        image[129:166, 453:552] = blue
        cv2.putText(image, "BRAND", (462, 155), cv2.FONT_HERSHEY_SIMPLEX,
                    .75, (255, 255, 255), 2)

        review, _ = server.review_watermark_mask(image, None, None)

        self.assertEqual(review[110, 518], 255)
        self.assertEqual(review[177, 455], 0)

    def test_red_corner_seal_mask_covers_stamp_without_selecting_red_device_control(self):
        image = np.full((600, 600, 3), 255, dtype=np.uint8)
        image[120:400, 107:510] = (155, 165, 175)
        red = (35, 35, 235)
        cv2.circle(image, (67, 122), 36, red, 3)
        cv2.circle(image, (67, 122), 28, red, 2)
        cv2.line(image, (27, 135), (110, 108), red, 7)
        cv2.circle(image, (210, 160), 14, red, -1)

        mask = server.red_corner_stamp_mask(image)

        self.assertIsNotNone(mask)
        self.assertEqual(mask[122, 67], 255)
        self.assertFalse(mask[:, 150:].any())

    def test_corner_badge_with_colored_header_and_gray_caption_frame(self):
        image = np.full((600, 600, 3), 255, dtype=np.uint8)
        cv2.rectangle(image, (453, 101), (556, 165), (145, 145, 145), 2)
        image[102:138, 454:556] = (175, 85, 25)
        image[145:149, 466:515] = (175, 85, 25)
        image[166:245, 458:478] = 55
        image[101:138, 44:148] = (175, 85, 25)

        result, removed = server.remove_framed_corner_badges(image, "opencv")

        self.assertTrue(removed)
        badge_area = result[104:161, 456:554]
        self.assertFalse(np.ptp(badge_area, axis=2).any())
        self.assertGreater(badge_area.mean(), 245)
        np.testing.assert_array_equal(result[176:245, 458:478], image[176:245, 458:478])
        np.testing.assert_array_equal(result[101:138, 44:148], image[101:138, 44:148])

    def test_restores_faint_stroke_at_bottom_of_stamp_on_flat_panel(self):
        panel = np.full((100, 140, 3), (213, 224, 238), dtype=np.uint8)
        panel[37:41, 65:75] = (65, 72, 85)
        opacity = np.zeros((45, 100), dtype=np.float32)
        opacity[39:, 5:95] = .16
        opacity[12:22, 45:55] = .16
        ink = np.array([206, 145, 45], dtype=np.float32)
        original = panel.copy()
        alpha = opacity[..., None]
        original[25:70, 20:120] = np.rint(
            original[25:70, 20:120] * (1 - alpha) + ink * alpha,
        )
        restored = original.copy()
        border = np.zeros(panel.shape[:2], dtype=np.uint8)

        restore_flat_stamp_surface(restored, original, border, (20, 25, 120, 70), opacity, ink)

        np.testing.assert_array_equal(restored[68, 40], panel[68, 40])
        np.testing.assert_array_equal(restored[39, 70], original[39, 70])

    def setUp(self):
        self.original = np.full((320, 420, 3), 255, dtype=np.uint8)
        cv2.putText(self.original, "SAMPLE", (18, 52), cv2.FONT_HERSHEY_SIMPLEX,
                    .8, (173, 93, 36), 2)
        self.original_mask = server.edge_watermark_mask(self.original)
        self.assertIsNotNone(self.original_mask)
        self.faded = self.original.copy()
        marked = self.original_mask != 0
        self.faded[marked] = np.rint(.36 * self.faded[marked] + .64 * 255)

    def test_only_retries_the_mark_found_on_the_original(self):
        cv2.putText(self.faded, "OTHER", (305, 52), cv2.FONT_HERSHEY_SIMPLEX,
                    .8, (173, 93, 36), 2)

        cleaned = server.retry_edge_residue(self.faded, self.original_mask)

        self.assertIsNotNone(cleaned)
        np.testing.assert_array_equal(cleaned[:, 250:], self.faded[:, 250:])
        mark = server.edge_watermark_mask(cleaned)
        self.assertFalse(mark[:, :250].any())
        self.assertTrue(mark[:, 250:].any())

    def test_keeps_first_result_when_retry_introduces_a_new_suspect_region(self):
        new_mark = np.full_like(self.original, 255)
        cv2.putText(new_mark, "OTHER", (305, 52), cv2.FONT_HERSHEY_SIMPLEX,
                    .8, (173, 93, 36), 2)

        with patch.object(server, "restore_flat_edges", return_value=self.faded.copy()):
            with patch.object(server, "retry_edge_residue", return_value=new_mark) as retry:
                raw, _, review = server.remove_watermark(self.original, None)

        retry.assert_called_once()
        output = cv2.imdecode(np.frombuffer(raw, np.uint8), cv2.IMREAD_COLOR)
        np.testing.assert_array_equal(output, self.faded)
        self.assertTrue(review)

    def test_finds_blue_footer_when_letter_cores_are_more_saturated(self):
        image = np.full((600, 600, 3), 255, dtype=np.uint8)
        cv2.rectangle(image, (235, 125), (365, 510), (152, 140, 133), -1)
        cv2.putText(image, "EXAMPLE.COM", (150, 554), cv2.FONT_HERSHEY_SIMPLEX,
                    1.25, (235, 210, 176), 3, cv2.LINE_AA)

        mask = server.edge_watermark_mask(image)

        self.assertIsNotNone(mask)
        self.assertTrue(mask[520:].any())
        self.assertFalse(mask[:511].any())

    def test_finds_pale_footer_close_to_the_bottom_of_a_device(self):
        image = np.full((600, 600, 3), 255, dtype=np.uint8)
        image[120:543, 185:415] = 92
        cv2.putText(image, "EXAMPLE.COM", (134, 581), cv2.FONT_HERSHEY_SIMPLEX,
                    1.35, (242, 221, 204), 3, cv2.LINE_AA)

        mask = server.edge_watermark_mask(image)
        self.assertIsNotNone(mask)
        self.assertFalse(mask[:543].any())
        cleaned = server.restore_flat_edges(image, mask, "opencv")

        np.testing.assert_array_equal(cleaned[:543], image[:543])
        np.testing.assert_array_equal(cleaned[543:], 255)

    def test_detects_blue_corner_url_on_dark_background_without_marking_model(self):
        image = np.full((417, 600, 3), (69, 92, 50), dtype=np.uint8)
        ink = (215, 24, 25)
        cv2.putText(image, "MODEL-1000", (350, 350), cv2.FONT_HERSHEY_SIMPLEX, .9, ink, 2, cv2.LINE_AA)
        cv2.putText(image, "www.sensor.com", (348, 386), cv2.FONT_HERSHEY_SIMPLEX, .9, ink, 2, cv2.LINE_AA)

        mask = server.blue_corner_url_mask(image)

        self.assertIsNotNone(mask)
        self.assertTrue(mask[366:, 340:].any())
        self.assertFalse(mask[:356].any())

    def test_hybrid_limits_yolo_to_confirmed_footer_strokes(self):
        image = np.zeros((100, 200, 3), np.uint8)
        boxes = np.full(image.shape[:2], 255, np.uint8)

        def recover(result, banner, repair):
            repair[85, 150] = 255
            return True

        with (patch.object(server, "restore_translucent_strip", recover),
              patch.object(server, "footer_residues", return_value=[]),
              patch.object(server, "restore_with_lama", return_value=image) as lama):
            server.restore_footer_hybrid(image, (100, 80, 200, 95), boxes)
        mask = lama.call_args.args[1]
        self.assertEqual(np.count_nonzero(mask), 9)
        self.assertEqual(mask[85, 151], 255)

    def test_hybrid_only_copies_iopaint_pixels_in_the_mask(self):
        mask = self.original_mask != 0

        def inpaint(request, **_):
            crop = server.decode(json.loads(request.data)["image"])
            output = np.full_like(crop, 225)
            return BytesIO(cv2.imencode(".png", output)[1].tobytes())

        with (patch.object(server, "lama_model", side_effect=ImportError),
              patch.object(server.watermark_models, "complete", side_effect=ImportError)):
            with patch.object(server, "urlopen", side_effect=inpaint) as iopaint:
                cleaned = server.restore_masked(self.original, self.original_mask, "hybrid")

        iopaint.assert_called_once()
        self.assertTrue(np.all(cleaned[mask] == 225))
        np.testing.assert_array_equal(cleaned[~mask], self.original[~mask])

    def test_hybrid_falls_back_when_both_lama_backends_are_unavailable(self):
        def restore(image, mask, engine, **options):
            if engine != "opencv":
                raise ConnectionError
            return original_restore(image, mask, engine, **options)

        original_restore = server.restore
        expected = server.restore_masked(self.original, self.original_mask, "opencv")
        with patch.object(server, "restore", side_effect=restore) as command:
            output = server.restore_masked(self.original, self.original_mask, "hybrid")
        self.assertEqual([call.args[2] for call in command.call_args_list],
                         ["lama", "iopaint", "opencv"])
        np.testing.assert_array_equal(output, expected)

    def test_finds_logo_on_color_gradient_without_selecting_product_handle(self):
        rows = np.arange(500, dtype=np.float32)[:, None]
        colors = np.concatenate((149 + rows * .21, 241 + rows * .023, 113 + rows * .28), axis=1)
        image = np.repeat(colors[:, None].astype(np.uint8), 500, axis=1)
        cv2.putText(image, "SAMPLE", (26, 65), cv2.FONT_HERSHEY_SIMPLEX, 1.1, (70, 100, 25), 3)
        cv2.rectangle(image, (70, 215), (425, 401), (210, 205, 210), -1)
        cv2.ellipse(image, (53, 423), (30, 9), -12, 0, 360, (25, 108, 224), 4)

        mask = server.edge_watermark_mask(image)

        self.assertIsNotNone(mask)
        self.assertTrue(mask[38:72, 24:145].any())
        self.assertFalse(mask[403:450, :100].any())

    def test_removes_faint_diagonal_text_repeated_on_an_axis_aligned_grid(self):
        y, _ = np.indices((500, 500), dtype=np.float32)
        background = np.stack([100 + y * .18, 175 + y * .10, 76 + y * .23], axis=2).astype(np.uint8)
        background[160:330, 170:320] = (109, 111, 123)
        cv2.line(background, (190, 222), (291, 222), (30, 50, 130), 4)
        tile = np.zeros((38, 68), dtype=np.uint8)
        cv2.putText(tile, "SAMPLE", (6, 25), cv2.FONT_HERSHEY_SIMPLEX, .49, 255, 1, cv2.LINE_AA)
        tile = cv2.warpAffine(tile, cv2.getRotationMatrix2D((34, 19), 20, 1), (68, 38))
        alpha = np.tile(tile, (14, 8))[:500, :500].astype(np.float32) * (.13 / 255)
        marked = np.rint(background * (1 - alpha[..., None]) + 255 * alpha[..., None]).astype(np.uint8)

        pattern = tiled_light_pattern(marked)

        self.assertIsNone(tiled_light_pattern(background))
        self.assertIsNotNone(pattern)
        corrected = undo_light_overlay(marked, *pattern)
        stroke = alpha > 0
        initial_error = np.abs(marked.astype(np.int16) - background)[stroke].mean()
        remaining_error = np.abs(corrected.astype(np.int16) - background)[stroke].mean()
        self.assertLess(remaining_error, .3 * initial_error)
        untouched = (pattern[0] == 0) & (pattern[1] < .013)
        np.testing.assert_array_equal(corrected[untouched], marked[untouched])

        # Only a few copies survive, so the whole-image detector no longer sees a grid.
        partial = background.copy()
        patch = np.s_[38:114, 68:204]
        partial[patch] = marked[patch]
        self.assertIsNone(tiled_light_pattern(partial))
        self.assertFalse(tiled_light_residue(background, *pattern).any())
        residue = tiled_light_residue(partial, *pattern)
        self.assertTrue(residue[patch].any())
        revised, remaining = retry_tiled_light_residue(partial, *pattern)
        self.assertLess(np.count_nonzero(remaining), np.count_nonzero(residue))
        np.testing.assert_array_equal(revised[155:], partial[155:])
