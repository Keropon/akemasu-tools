// JtAddr.java - dump a jumptable: resolve each dword target to a function (create if missing).
// Usage: analyzeHeadless ... -postScript JtAddr.java <outfile> <jt-addr1> [jt-addr2 ...]
import ghidra.app.script.GhidraScript;
import ghidra.program.model.address.Address;
import ghidra.program.model.listing.*;
import ghidra.program.model.mem.Memory;
import java.io.PrintWriter;

public class JtAddr extends GhidraScript {
    public void run() throws Exception {
        String[] args = getScriptArgs();
        PrintWriter w = new PrintWriter(args[0], "UTF-8");
        Memory mem = currentProgram.getMemory();
        FunctionManager fm = currentProgram.getFunctionManager();
        AddressSpaceSpace: {
            for (int k = 1; k < args.length; k++) {
                long a = Long.decode(args[k]);
                w.println("# === jumptable 0x" + Long.toHexString(a) + " ===");
                int shown = 0;
                for (int i = 0; i < 512; i += 4) {
                    long at = a + i;
                    int v = mem.getInt(currentProgram.getAddressFactory().getDefaultAddressSpace().getAddress(at));
                    if (v == 0) break;
                    if (i >= 64) break; // most jt are <= 64 bytes; cap to keep output sane
                    Address t = currentProgram.getAddressFactory().getDefaultAddressSpace().getAddress(v & 0xffffffffL);
                    Function f = fm.getFunctionContaining(t);
                    if (f == null) {
                        try { f = createFunction(t, null); } catch (Exception e) {}
                    }
                    String name = f != null ? f.getName() : "?";
                    w.println(String.format("  [0x%02x] -> 0x%08x  %s", i/4, v & 0xffffffffL, name));
                    shown++;
                }
                w.println("  (" + shown + " entries)");
            }
        }
        w.close();
        println("WROTE " + args[0]);
    }
}