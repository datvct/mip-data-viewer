import unittest

import cv2
import numpy as np

from contact_overlay import blue_corner_url_mask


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

    def test_plain_model_number_is_protected(self):
        image = np.full((500, 500, 3), 255, np.uint8)
        cv2.putText(image, "MODEL 12345", (300, 480), 0, .7, (200, 80, 30), 2)
        self.assertIsNone(blue_corner_url_mask(image))
