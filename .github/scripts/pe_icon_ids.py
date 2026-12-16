"""Imprime los ID de los grupos de iconos (RT_GROUP_ICON) de un ejecutable PE."""
import struct
import sys

RT_GROUP_ICON = 14


def main(path):
    with open(path, "rb") as f:
        data = f.read()
    pe = struct.unpack_from("<I", data, 0x3C)[0]
    sections = struct.unpack_from("<H", data, pe + 6)[0]
    opt_size = struct.unpack_from("<H", data, pe + 20)[0]
    opt = pe + 24
    magic = struct.unpack_from("<H", data, opt)[0]
    datadir = opt + (112 if magic == 0x20B else 96)
    rsrc_rva = struct.unpack_from("<I", data, datadir + 2 * 8)[0]
    if rsrc_rva == 0:
        return
    sect = opt + opt_size
    base = None
    for i in range(sections):
        s = sect + i * 40
        vsize, va, rsize, raw = struct.unpack_from("<IIII", data, s + 8)
        if va <= rsrc_rva < va + max(vsize, rsize):
            base = raw + (rsrc_rva - va)
            break
    if base is None:
        return

    def entries(offset):
        named, ids = struct.unpack_from("<HH", data, base + offset + 12)
        for i in range(named + ids):
            name, target = struct.unpack_from("<II", data, base + offset + 16 + i * 8)
            yield name, target

    for name, target in entries(0):
        if not name & 0x80000000 and name == RT_GROUP_ICON and target & 0x80000000:
            for res_name, _ in entries(target & 0x7FFFFFFF):
                if not res_name & 0x80000000:
                    print(res_name)


if __name__ == "__main__":
    main(sys.argv[1])
