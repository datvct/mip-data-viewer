import base64
import unittest

import cv2
import numpy as np

import server


class TransparentWatermarkTests(unittest.TestCase):
    def test_hidden_stripes_and_inset_address(self):
        raw = np.zeros((500, 500, 4), np.uint8)
        raw[::2, :, :3] = (10, 50, 200)
        raw[70:450, 100:300] = (20, 150, 220, 255)
        cv2.putText(raw, "www.example.com", (235, 490),
                    cv2.FONT_HERSHEY_SIMPLEX, .55, (190, 65, 0, 150), 1)
        data = base64.b64encode(cv2.imencode(".png", raw)[1]).decode()
        image, source = server.watermark_source(data)
        self.assertTrue((image[:60] == 255).all())
        output, _, _ = server.remove_watermark(image, None, source=source)
        self.assertIsNotNone(output)
        result = cv2.imdecode(np.frombuffer(output, np.uint8), -1)
        self.assertFalse(result[460:, :, 3].any())
        np.testing.assert_array_equal(result[70:450, 100:300],
                                      raw[70:450, 100:300])
