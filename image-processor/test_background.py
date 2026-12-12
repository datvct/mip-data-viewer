import unittest

import numpy as np

from background import recover_front_panel, change_background, recover_package, recover_pale_foreground, trim_round_cast_shadow


class PaleForegroundTest(unittest.TestCase):
    def test_cable_needs_contact_with_base(self):
        from background import recover_attached_cables
        color = np.full((400, 400, 3), 180, np.uint8)
        alpha = np.zeros((400, 400), np.uint8)
        alpha[100:360, 40:370] = 255
        alpha[343:, 100:160] = 0
        color[343:351, 100:160] = (0, 90, 190)
        color[350:390, 125:132] = (0, 90, 190)
        color[370:380, 220:280] = (0, 90, 190)
        result = recover_attached_cables(color, alpha)
        self.assertEqual(result[355, 120], 255)
        self.assertEqual(result[385, 130], 255)
        self.assertEqual(result[375, 225], 0)

    def test_panel_gap_requires_visible_bottom_lip(self):
        alpha = np.zeros((400, 400), np.uint8)
        alpha[120:330, 55:345] = 255
        alpha[260:330, 215:292] = 0
        color = np.full((400, 400, 3), 190, np.uint8)
        color[330:337, 55:345] = 70
        color[330:337, 215:292] = 190
        np.testing.assert_array_equal(recover_front_panel(color, alpha), alpha)
        color[330:337, 215:292] = 70
        result = recover_front_panel(color, alpha)
        self.assertTrue(np.all(result[260:328, 215:292] == 255))
        self.assertFalse(result[330:].any())

    def test_preserves_close_up_package_only_with_confirmed_edges(self):
        color = np.full((400, 400, 3), (140, 190, 220), np.uint8)
        for y in range(400):
            margin = max(0, 46 - y//6)
            color[y, margin:400-margin] = 45 if y < 14 else 160
        alpha = np.zeros((400, 400), np.uint8)
        alpha[160:380, 70:330] = 255
        fixed = recover_package(color, alpha)
        self.assertEqual(fixed[70, 200], 255)
        self.assertEqual(fixed[70, 5], 0)
        self.assertEqual(fixed[5, 200], 0)
        color[:, :55] = 160
        np.testing.assert_array_equal(recover_package(color, alpha), alpha)

    def test_guided_background_excludes_objects_outside_selection(self):
        image = np.full((100, 140, 3), 245, dtype=np.uint8)
        image[35:70, 20:65] = 150
        image[25:75, 90:120] = 85

        result = change_background(image, "transparent", region=[.08, .24, .53, .82])

        self.assertEqual(result.shape, (100, 140, 4))
        self.assertEqual(result[50, 45, 3], 255)
        self.assertEqual(result[50, 105, 3], 0)

    def test_recovers_connected_pale_surface_on_flat_background(self):
        image = np.full((90, 110, 3), 247, dtype=np.uint8)
        image[20:70, 25:60] = 190
        image[20:70, 60:85] = 244
        image[5:12, 90:100] = 244
        foreground = np.zeros(image.shape[:2], dtype=bool)
        foreground[20:70, 25:60] = True

        recovered = recover_pale_foreground(image, foreground)

        self.assertTrue(recovered[20:70, 60:85].all())
        self.assertFalse(recovered[5:12, 90:100].any())
        self.assertFalse(recovered[:, 0].any())

    def test_no_expansion_when_border_has_visible_texture(self):
        image = np.full((90, 110, 3), 247, dtype=np.uint8)
        image[::2, :] = 228
        foreground = np.zeros(image.shape[:2], dtype=bool)
        foreground[20:70, 25:60] = True

        self.assertTrue(np.array_equal(recover_pale_foreground(image, foreground), foreground))

    def test_trims_soft_round_shadow_without_discarding_the_product(self):
        y, x = np.indices((320, 320))
        radius = np.hypot(x - 160, y - 160)
        foreground = radius <= 110
        shade = np.where(radius <= 92, 246, np.clip(212 + 1.9 * (radius - 92), 212, 247))
        image = np.repeat(shade.astype(np.uint8)[:, :, None], 3, axis=2)

        trimmed = trim_round_cast_shadow(image, foreground)

        self.assertTrue(trimmed[radius <= 89].all())
        self.assertFalse(trimmed[radius >= 98].any())

    def test_preserves_rounded_object_with_a_solid_outer_ring(self):
        y, x = np.indices((320, 320))
        radius = np.hypot(x - 160, y - 160)
        foreground = radius <= 110
        shade = np.where(radius <= 92, 246, np.where(foreground, 224, 255))
        image = np.repeat(shade.astype(np.uint8)[:, :, None], 3, axis=2)

        self.assertTrue(np.array_equal(trim_round_cast_shadow(image, foreground), foreground))
