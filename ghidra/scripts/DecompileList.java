// DecompileList.java — decompile specific functions by address.
// Usage: analyzeHeadless ... -postScript DecompileList.java <out.c> <addr1> <addr2> ...
import ghidra.app.script.GhidraScript;
import ghidra.app.decompiler.DecompInterface;
import ghidra.app.decompiler.DecompileResults;
import ghidra.program.model.listing.Function;
import ghidra.program.model.address.Address;
import java.io.PrintWriter;

public class DecompileList extends GhidraScript {
    @Override
    public void run() throws Exception {
        String[] args = getScriptArgs();
        String outPath = args[0];
        PrintWriter w = new PrintWriter(outPath, "UTF-8");
        DecompInterface decomp = new DecompInterface();
        decomp.openProgram(currentProgram);
        w.println("// Decompiled: " + currentProgram.getName());
        w.println();
        for (int i = 1; i < args.length; i++) {
            long addr = Long.decode(args[i]);
            Address a = currentProgram.getAddressFactory().getDefaultAddressSpace().getAddress(addr);
            Function f = currentProgram.getFunctionManager().getFunctionContaining(a);
            if (f == null) {
                f = createFunction(a, "FUN_" + Long.toHexString(addr));
                println("created FUN_" + Long.toHexString(addr));
            }
            if (f == null) {
                w.println("/* NO FUNCTION at " + args[i] + " */");
                continue;
            }
            w.println("/* ===== " + f.getName() + " @ " + f.getEntryPoint() + " =====");
            w.println("   size=0x" + Long.toHexString(f.getBody().getNumAddresses()) + " */");
            DecompileResults res = decomp.decompileFunction(f, 60, monitor);
            if (res != null && res.decompileCompleted()) {
                w.println(res.getDecompiledFunction().getC());
            } else {
                w.println("/* DECOMPILE FAILED */");
            }
            w.println();
        }
        w.close();
        decomp.dispose();
        println("done: " + outPath);
    }
}
