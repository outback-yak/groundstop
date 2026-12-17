import unittest
from slugify import slugify

class T(unittest.TestCase):
    def test_lower(self): self.assertEqual(slugify("Hello"), "hello")
    def test_hyphens(self): self.assertEqual(slugify("a  b, c!"), "a-b-c")
    def test_ends(self): self.assertEqual(slugify("  -hi-  "), "hi")
    def test_accents(self): self.assertEqual(slugify("café"), "cafe")
    def test_empty(self): self.assertEqual(slugify(""), "")

if __name__ == "__main__":
    unittest.main()
