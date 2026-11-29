// JtDecomp.java - decompile every function pointed to by the given pointer tables.
// Usage: analyzeHeadless ... -postScript JtDecomp.java <outfile> <table-addr> [table-addr...]
import ghidra.app.script.GhidraScript;
import ghidra.app.decompiler.DecompInterface;
import ghidra.app.decompiler.DecompileResults;
import ghidra.program.model.address.Address;
import ghidra.program.model.listing.*;
import ghidra.program.model.mem.Memory;
import java.io.PrintWriter;
import java.util.*;

public class JtDecomp extends GhidraScript {
    public void run() throws Exception {
        String[] args = getScriptArgs();
        PrintWriter w = new PrintWriter(args[0], "UTF-8");
        Memory mem = currentProgram.getMemory();
        FunctionManager fm = currentProgram.getFunctionManager();
        TreeSet<Long> targets = new TreeSet<>();
        for (int k = 1; k < args.length; k++) {
            long base = Long.decode(args[k]);
            for (int i = 0; i < 512; i += 4) {
                int v = mem.getInt(currentProgram.getAddressFactory().getDefaultAddressSpace().getAddress(base + i));
                if (v == 0) break;
                targets.add(v & 0xffffffffL);
            }
        }
        DecompInterface decomp = new DecompInterface();
        decomp.openProgram(currentProgram);
        int n = 0;
        for (long t : targets) {
            Address a = currentProgram.getAddressFactory().getDefaultAddressSpace().getAddress(t);
            Function f = fm.getFunctionAt(a);
            if (f == null) {
                try { f = createFunction(a, null); } catch (Exception e) { f = null; }
            }
            if (f == null) { w.println("/* no function at " + a + " */"); continue; }
            w.println("/* ===== " + f.getName() + " @ " + f.getEntryPoint() + " size=" + f.getBody().getNumAddresses() + " ===== */");
            DecompileResults res = decomp.decompileFunction(f, 120, monitor);
            if (res.decompileCompleted()) w.println(res.getDecompiledFunction().getC());
            else w.println("/* decompile failed: " + res.getErrorMessage() + " */");
            w.println();
            n++;
        }
        decomp.dispose();
        w.close();
        println("WROTE " + args[0] + " (" + n + " funcs)");
    }
}