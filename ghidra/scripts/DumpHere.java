// DumpHere.java - disassemble at addr, create function there, decompile it.
// Usage: analyzeHeadless ... -postScript DumpHere.java <addr> <outfile>
import ghidra.app.script.GhidraScript;
import ghidra.app.decompiler.DecompInterface;
import ghidra.app.decompiler.DecompileResults;
import ghidra.program.model.address.Address;
import ghidra.program.model.listing.*;
import java.io.PrintWriter;

public class DumpHere extends GhidraScript {
    public void run() throws Exception {
        String[] args = getScriptArgs();
        Address a = currentProgram.getAddressFactory().getDefaultAddressSpace().getAddress(Long.decode(args[0]));
        PrintWriter w = new PrintWriter(args[1], "UTF-8");
        disassemble(a);
        FunctionManager fm = currentProgram.getFunctionManager();
        Function f = fm.getFunctionContaining(a);
        if (f == null) {
            f = fm.getFunctionAt(a);
            if (f == null) { try { f = createFunction(a, null); } catch (Exception e) {} }
        }
        if (f == null) { w.println("/* failed @ " + a + " */"); w.close(); return; }
        w.println("// function " + f.getName() + " @ " + f.getEntryPoint() + " size=0x" + Long.toHexString(f.getBody().getNumAddresses()));
        DecompInterface decomp = new DecompInterface();
        decomp.openProgram(currentProgram);
        DecompileResults res = decomp.decompileFunction(f, 180, monitor);
        if (res.decompileCompleted()) w.println(res.getDecompiledFunction().getC());
        else w.println("/* decompile failed: " + res.getErrorMessage() + " */");
        decomp.dispose();
        w.close();
        println("WROTE " + args[1]);
    }
}