"""Generated inputs for the optional paired Android reader journey."""
import io
import math
import random
import struct
import zipfile
import zlib


def chart(size):
    # A 36 MP survey map with one-pixel alternating lines in the centre.
    def chunk(tag, data):
        return struct.pack(">I", len(data)) + tag + data + struct.pack(">I", zlib.crc32(tag + data))

    width, height = 4000, 9000
    palette = bytes(v for i in range(256) for v in (i, min(i + 22, 255), min(i + 28, 255)))
    rng = random.Random(87)
    encoder = zlib.compressobj(1)
    compressed = bytearray()
    for y in range(height):
        row = bytearray(b"\xdf" * width)
        if y % 300 < 4:
            row[:] = b"\xc4" * width
        else:
            row[::250] = b"\xc4" * 16
        x = 2000 + round(800 * math.sin((y - 4500) / 470))
        row[x-240:x+240] = rng.randbytes(480)
        row[x-180:x+180] = b"\x46" * 360
        if y % 1500 < 80:
            row[x-310:x+310] = b"\x18" * 620
        if 4400 <= y < 4700:
            row[1840:2160] = b"\x18\xf6" * 160
        compressed.extend(encoder.compress(b"\0" + row))
    compressed.extend(encoder.flush())
    header = b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", width, height, 8, 3, 0, 0, 0))
    body = header + chunk(b"PLTE", palette) + chunk(b"IDAT", compressed)
    end = chunk(b"IEND", b"")
    return body + chunk(b"paDd", bytes(size - len(body) - len(end) - 12)) + end


def pages(size, count=38):
    # Each page has distinct text. Keep padding outside page streams.
    out = io.BytesIO()
    offsets = []

    def obj(value):
        offsets.append(out.tell())
        out.write(f"{len(offsets)} 0 obj\n{value}\nendobj\n".encode())

    out.write(b"%PDF-1.7\n")
    obj("<< /Type /Catalog /Pages 2 0 R >>")
    kids = " ".join(f"{4+2*i} 0 R" for i in range(count))
    obj(f"<< /Type /Pages /Count {count} /Kids [{kids}] >>")
    obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
    for i in range(count):
        obj("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 420 594] /Resources "
            f"<< /Font << /F 3 0 R >> >> /Contents {5+2*i} 0 R >>")
        text = (f"BT 0.1 0.2 0.3 rg /F 16 Tf 36 538 Td (RIVER ATLAS     /     {i+1:02}) Tj "
                "/F 32 Tf 0 -64 Td (Survey checks) Tj /F 19 Tf 0 -58 Td (Review both sides of the crossing.) Tj "
                "0 -80 Td (North bank) Tj 0 -36 Td (Record the depth at the marker.) Tj "
                "0 -80 Td (South bank) Tj 0 -36 Td (Check the path to the bridge.) Tj ET")
        obj(f"<< /Length {len(text)} >>\nstream\n{text}\nendstream")
    xref = f"xref\n0 {len(offsets)+1}\n0000000000 65535 f \n" + "".join(f"{off:010} 00000 n \n" for off in offsets)
    xref += f"trailer\n<< /Size {len(offsets)+1} /Root 1 0 R >>\nstartxref\n"
    start = size - len(xref) - len("00000000\n%%EOF\n")
    out.write(b" " * (start - out.tell() - 1) + b"\n")
    out.write(f"{xref}{start:08}\n%%EOF\n".encode())
    return out.getvalue()


def media():
    mib = 1 << 20
    image = chart(16*mib+1)
    pdf = pages(round(20.8*mib))
    archive = io.BytesIO()
    with zipfile.ZipFile(archive, "w") as bundle:
        bundle.writestr("Maps/display.png", image)
        bundle.writestr("Checks.pdf", pdf)
        bundle.writestr("Field notes.md", "# North bank")
        bundle.writestr("Maps/unsafe.html", "<script>throw 1</script>")
        # Include the exact remaining space in an unsupported entry.
        bundle.writestr("Maps/raw.bin", bytes(50*mib-1 - archive.tell() - 30 - len("Maps/raw.bin")
                                               - sum(46 + len(n) for n in bundle.namelist() + ["Maps/raw.bin"]) - 22))
    assert len(archive.getvalue()) == 50*mib-1
    return {"display.png": image, "Checks.pdf": pdf, "screenshots.zip": archive.getvalue(),
            "below.pdf": pages(16*mib-1)}
